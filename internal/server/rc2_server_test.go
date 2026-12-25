package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"openatlas/internal/github"
	"openatlas/internal/model"
)

func TestSessionManagerBoundedEvictsOldest(t *testing.T) {
	m := NewSessionManager(time.Hour)
	m.SetMaxSessions(3)
	now := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	m.now = func() time.Time { return now }
	var ids []string
	for i := 0; i < 5; i++ {
		now = now.Add(time.Second)
		s, err := m.Create("u", "owner")
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, s.ID)
	}
	if m.Count() != 3 {
		t.Fatalf("count=%d, want 3", m.Count())
	}
	for i := 0; i < 2; i++ {
		if _, ok := m.Get(ids[i]); ok {
			t.Fatalf("oldest session %d not evicted", i)
		}
	}
	for i := 2; i < 5; i++ {
		if _, ok := m.Get(ids[i]); !ok {
			t.Fatalf("recent session %d missing", i)
		}
	}
}

func TestLoginLimiterBoundedEvictsAndPrunesStale(t *testing.T) {
	l := NewLoginLimiter(3, time.Minute, time.Minute)
	now := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	l.now = func() time.Time { return now }
	for i := 0; i < MaxLimiterEntries+50; i++ {
		now = now.Add(time.Microsecond)
		l.RecordFailure(fmt.Sprintf("198.51.100.%d", i))
	}
	if l.Count() > MaxLimiterEntries {
		t.Fatalf("limiter entries=%d exceeds cap %d", l.Count(), MaxLimiterEntries)
	}
	// Stale entries are pruned first when time advances beyond window/lockout.
	now = now.Add(10 * time.Minute)
	l.RecordFailure("203.0.113.1")
	if l.Count() != 1 {
		t.Fatalf("stale entries not pruned: count=%d", l.Count())
	}
}

func TestLoginArgon2SemaphoreBusy(t *testing.T) {
	e := newTestEnv(t, ModeServer, nil, nil)
	// Simulate an in-flight password verification holding the global slot.
	e.srv.loginSem <- struct{}{}
	start := time.Now()
	status, hdr, body := e.do(t, nil, "POST", "/api/auth/login",
		[]byte(`{"username":"admin","password":"S3cure-Admin-Pass!"}`), nil)
	<-e.srv.loginSem
	if status != 429 {
		t.Fatalf("status=%d body=%s", status, body)
	}
	if eb := decodeErr(t, body); eb.Error.Code != "login_busy" {
		t.Fatalf("code=%q want login_busy", eb.Error.Code)
	}
	if hdr.Get("Retry-After") == "" {
		t.Fatalf("missing Retry-After header")
	}
	if d := time.Since(start); d < 2500*time.Millisecond || d > 5*time.Second {
		t.Fatalf("busy wait=%s, expected bounded ~3s", d)
	}
	// Once the slot is free login succeeds and concurrency slot is released.
	status, _, body = e.do(t, nil, "POST", "/api/auth/login",
		[]byte(`{"username":"admin","password":"S3cure-Admin-Pass!"}`), nil)
	if status != 200 {
		t.Fatalf("login after release status=%d body=%s", status, body)
	}
	select {
	case e.srv.loginSem <- struct{}{}:
		<-e.srv.loginSem
	default:
		t.Fatalf("login semaphore leaked")
	}
}

func TestLaunchTokenOneTimeConcurrentAndBounded(t *testing.T) {
	e := newTestEnv(t, ModeLocal, func(cfg *Config) { cfg.ControlToken = "control-secret-xyz" }, nil)
	// Concurrent replay of the initial launch token: exactly one wins.
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok := 0
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			status, _, _ := e.do(t, nil, "POST", "/api/auth/local", []byte(`{"token":"test-launch-token-123"}`), nil)
			if status == 200 {
				mu.Lock()
				ok++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if ok != 1 {
		t.Fatalf("one-time token succeeded %d times, want 1", ok)
	}
	// Reopen control token errors and success shape (relative URL, no absolute leak).
	status, _, body := e.do(t, nil, "POST", "/api/app/reopen", nil, map[string]string{"X-OpenAtlas-Control": "wrong"})
	if status != 403 || decodeErr(t, body).Error.Code != "forbidden" {
		t.Fatalf("wrong control status=%d body=%s", status, body)
	}
	status, _, body = e.do(t, nil, "POST", "/api/app/reopen", nil, map[string]string{"X-OpenAtlas-Control": "control-secret-xyz"})
	if status != 200 {
		t.Fatalf("reopen status=%d body=%s", status, body)
	}
	var rr struct {
		LoginURL string `json:"login_url"`
		Expires  int    `json:"expires_in_seconds"`
	}
	if err := json.Unmarshal(body, &rr); err != nil || rr.LoginURL == "" || rr.Expires != 600 {
		t.Fatalf("reopen body=%s err=%v", body, err)
	}
	tok := rr.LoginURL[len("/auth/local?token="):]
	if !e.srv.consumeLaunchToken(tok) {
		t.Fatalf("reopen token not usable")
	}
	if e.srv.consumeLaunchToken(tok) {
		t.Fatalf("reopen token replay accepted")
	}
	// Live launch token map remains bounded.
	for i := 0; i < 40; i++ {
		if _, err := e.srv.IssueLaunchToken(); err != nil {
			t.Fatal(err)
		}
	}
	e.srv.launchMu.Lock()
	n := len(e.srv.launchTokens)
	e.srv.launchMu.Unlock()
	if n > 16 {
		t.Fatalf("launch token map grew to %d, cap is 16", n)
	}
}

func TestProxyTrustAndHostBoundaries(t *testing.T) {
	e := newTestEnv(t, ModeServer, func(cfg *Config) {
		cfg.TrustProxy = true
		cfg.TrustedProxyCIDRs = []string{"203.0.113.0/24"}
		cfg.AllowedHosts = []string{"atlas.example.com", "*.example.org"}
	}, nil)
	mkReq := func(remote, xff string) *http.Request {
		r := httptest.NewRequest("GET", "/api/health", nil)
		r.RemoteAddr = remote
		if xff != "" {
			r.Header.Set("X-Forwarded-For", xff)
		}
		return r
	}
	// Untrusted public peer: forwarded headers ignored.
	untrusted := mkReq("198.51.100.7:5555", "1.2.3.4")
	if e.srv.proxyTrusted(untrusted) {
		t.Fatalf("untrusted public peer must not be trusted")
	}
	if got := e.srv.clientIP(untrusted); got != "198.51.100.7" {
		t.Fatalf("clientIP untrusted=%q, want direct peer", got)
	}
	// Explicitly configured proxy CIDR trusted; right-most XFF entry is used.
	trustedCIDR := mkReq("203.0.113.9:443", "6.6.6.6, 198.51.100.23")
	if !e.srv.proxyTrusted(trustedCIDR) {
		t.Fatalf("configured proxy CIDR should be trusted")
	}
	if got := e.srv.clientIP(trustedCIDR); got != "198.51.100.23" {
		t.Fatalf("clientIP trusted=%q", got)
	}
	// Default loopback/private trust still works when no CIDR list is configured.
	e2 := newTestEnv(t, ModeServer, func(cfg *Config) { cfg.TrustProxy = true }, nil)
	if !e2.srv.proxyTrusted(mkReq("127.0.0.1:1234", "")) || !e2.srv.proxyTrusted(mkReq("10.1.2.3:1234", "")) {
		t.Fatalf("loopback/private peer should be trusted when TrustProxy enabled")
	}
	if e2.srv.proxyTrusted(mkReq("198.51.100.7:5555", "")) {
		t.Fatalf("public peer trusted by default")
	}
	// Local mode never trusts forwarded headers.
	e3 := newTestEnv(t, ModeLocal, func(cfg *Config) { cfg.TrustProxy = true }, nil)
	if e3.srv.proxyTrusted(mkReq("127.0.0.1:1", "")) {
		t.Fatalf("local mode must not trust proxy headers")
	}
	// Host allowlist rejects unlisted IP literal and unlisted domains, allows patterns.
	for host, want := range map[string]bool{
		"atlas.example.com:443": true, "a.example.org": true, "a.b.example.org": true,
		"198.51.100.1:8080": false, "evil.com": false, "localhost:8080": true,
	} {
		if got := e.srv.hostAllowed(host); got != want {
			t.Errorf("hostAllowed(%q)=%v want %v", host, got, want)
		}
	}
}

func TestMaintenanceAPIAndBlockedState(t *testing.T) {
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"total_count":0,"incomplete_results":false,"items":[]}`))
	}))
	defer gh.Close()
	e := newTestEnv(t, ModeLocal, func(cfg *Config) {
		gc := github.NewClient("")
		gc.BaseURL = gh.URL
		gc.MinInterval = 0
		gc.HTTP = gh.Client()
		cfg.GitHubClient = gc
		cfg.CollectorOptions.Queries = []github.SearchQuery{{ID: "empty", Query: "empty"}}
		cfg.CollectorOptions.MaxRepos = 50000
		cfg.CollectorOptions.BackupKeep = 3
		cfg.CollectorOptions.SyncKeep = 50
		cfg.CollectorOptions.ReviewLimit = -1
	}, testRawRepos())
	usage, err := e.store.DataUsage(e.dir)
	if err != nil {
		t.Fatal(err)
	}
	budget := usage.Total + 4*1024*1024
	e.srv.cfg.TotalBudget = budget
	sess := e.session(t, "local", "owner")
	h := authHdr(sess, true)

	// Budget blocked: persisted guard blocks sync + adding favorites, but un-favorite remains possible.
	big := make([]byte, 8*1024*1024)
	if err := os.WriteFile(filepath.Join(e.dir, "big.bin"), big, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := e.store.RefreshStorageGuard(e.dir, 1000, budget); err != nil {
		t.Fatal(err)
	}
	status, _, body := e.do(t, nil, "POST", "/api/sync", nil, h)
	if status != http.StatusInsufficientStorage || decodeErr(t, body).Error.Code != "storage_blocked" {
		t.Fatalf("blocked sync status=%d body=%s", status, body)
	}
	status, _, body = e.do(t, nil, "PUT", "/api/repos/1/favorite", []byte(`{"favorite":true}`), h)
	if status != http.StatusInsufficientStorage || decodeErr(t, body).Error.Code != "storage_blocked" {
		t.Fatalf("blocked favorite status=%d body=%s", status, body)
	}
	status, _, _ = e.do(t, nil, "PUT", "/api/repos/1/favorite", []byte(`{"favorite":false}`), h)
	if status != 200 {
		t.Fatalf("unfavorite while blocked should succeed, status=%d", status)
	}
	status, _, body = e.do(t, nil, "GET", "/api/meta", nil, h)
	if status != 200 {
		t.Fatalf("meta status=%d", status)
	}
	var meta model.Meta
	if err := json.Unmarshal(body, &meta); err != nil {
		t.Fatal(err)
	}
	if meta.Features.CanSync || !meta.Storage.Blocked || meta.Storage.TotalBytes <= meta.Storage.BudgetBytes {
		t.Fatalf("meta blocked state wrong: features=%+v storage=%+v", meta.Features, meta.Storage)
	}
	// Manual maintenance via API can reclaim budget and unblock.
	_ = os.Remove(filepath.Join(e.dir, "big.bin"))
	status, _, body = e.do(t, nil, "POST", "/api/maintenance", nil, h)
	if status != 200 {
		t.Fatalf("maintenance status=%d body=%s", status, body)
	}
	var report model.MaintenanceReport
	if err := json.Unmarshal(body, &report); err != nil || report.Blocked {
		t.Fatalf("maintenance report=%+v err=%v", report, err)
	}
	if report.BackupFile == "" {
		t.Fatalf("manual maintenance did not create a backup: %+v", report)
	}
	if _, err := os.Stat(report.BackupFile); err != nil {
		t.Fatalf("backup file missing: %v", err)
	}
	if blocked, _, _ := e.store.StorageBlocked(); blocked {
		t.Fatalf("guard still blocked after maintenance reclaimed space")
	}
	status, _, body = e.do(t, nil, "POST", "/api/sync", nil, h)
	if status != 202 {
		t.Fatalf("sync should start after unblock, status=%d body=%s", status, body)
	}
	// Wait for the background sync goroutine (no queries configured) to finish.
	deadline := time.Now().Add(5 * time.Second)
	for e.srv.syncIsRunning() && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if e.srv.syncIsRunning() {
		t.Fatalf("sync did not finish")
	}

	// Mutual exclusion: maintenance is refused while a sync or maintenance is active.
	e.srv.mu.Lock()
	e.srv.maintRunning = true
	e.srv.mu.Unlock()
	status, _, body = e.do(t, nil, "POST", "/api/maintenance", nil, h)
	if status != 409 || decodeErr(t, body).Error.Code != "sync_in_progress" {
		t.Fatalf("maintenance while maint active status=%d body=%s", status, body)
	}
	status, _, body = e.do(t, nil, "POST", "/api/sync", nil, h)
	if status != 409 || decodeErr(t, body).Error.Code != "sync_in_progress" {
		t.Fatalf("sync while maint active status=%d body=%s", status, body)
	}
	e.srv.mu.Lock()
	e.srv.maintRunning = false
	e.srv.mu.Unlock()
}

func TestLicenseForkAPIFiltersAndValidation(t *testing.T) {
	raws := []model.RawRepo{
		{ID: 11, FullName: "acme/mit", HTMLURL: "https://github.com/acme/mit", Description: "mit repo", License: "MIT", Stars: 10, GitHubUpdated: "2026-12-20T00:00:00Z"},
		{ID: 12, FullName: "acme/other", HTMLURL: "https://github.com/acme/other", Description: "other license", License: "Other", Stars: 20, GitHubUpdated: "2026-12-20T00:00:00Z"},
		{ID: 13, FullName: "acme/unknown", HTMLURL: "https://github.com/acme/unknown", Description: "no license", Stars: 30, GitHubUpdated: "2026-12-20T00:00:00Z"},
		{ID: 14, FullName: "acme/forked", HTMLURL: "https://github.com/acme/forked", Description: "fork repo", License: "MIT", IsFork: true, Stars: 40, GitHubUpdated: "2026-12-20T00:00:00Z"},
	}
	e := newTestEnv(t, ModeLocal, nil, raws)
	sess := e.session(t, "local", "owner")
	h := authHdr(sess, true)
	ids := func(q string) []int64 {
		status, _, body := e.do(t, nil, "GET", "/api/repos?"+q, nil, h)
		if status != 200 {
			t.Fatalf("%s status=%d body=%s", q, status, body)
		}
		var lr model.RepoList
		if err := json.Unmarshal(body, &lr); err != nil {
			t.Fatal(err)
		}
		var out []int64
		for _, it := range lr.Items {
			out = append(out, it.ID)
		}
		return out
	}
	eq := func(a []int64, b ...int64) bool {
		if len(a) != len(b) {
			return false
		}
		for i := range a {
			if a[i] != b[i] {
				return false
			}
		}
		return true
	}
	if got := ids("license=other"); !eq(got, 12) {
		t.Fatalf("license=other -> %v", got)
	}
	if got := ids("license=unknown"); !eq(got, 13) {
		t.Fatalf("license=unknown -> %v", got)
	}
	if got := ids("license=mit"); !eq(got, 11) {
		t.Fatalf("license=mit default excl fork -> %v", got)
	}
	if got := ids("license=mit&fork=include"); !eq(got, 11, 14) && !eq(got, 14, 11) {
		t.Fatalf("license=mit&fork=include -> %v", got)
	}
	if got := ids("fork=only"); !eq(got, 14) {
		t.Fatalf("fork=only -> %v", got)
	}
	if got := ids("fork=include"); len(got) != 4 {
		t.Fatalf("fork=include -> %v", got)
	}
	if got := ids("license=MIT"); !eq(got, 11) {
		t.Fatalf("license case-insensitive -> %v", got)
	}
	// Validation errors.
	for _, q := range []string{"fork=bad", "license=" + strings.Repeat("a", 65)} {
		status, _, body := e.do(t, nil, "GET", "/api/repos?"+q, nil, h)
		if status != 400 {
			t.Fatalf("%s status=%d body=%s", q, status, body)
		}
	}
	// Control characters in license rejected.
	status, _, body := e.do(t, nil, "GET", "/api/repos?license=a%00b", nil, h)
	if status != 400 {
		t.Fatalf("license control char status=%d body=%s", status, body)
	}
	// Meta exposes license facet and synced seed metadata.
	status, _, body = e.do(t, nil, "GET", "/api/meta", nil, h)
	if status != 200 {
		t.Fatalf("meta status=%d", status)
	}
	var meta model.Meta
	if err := json.Unmarshal(body, &meta); err != nil {
		t.Fatal(err)
	}
	if len(meta.Licenses) < 2 {
		t.Fatalf("licenses facet=%+v", meta.Licenses)
	}
	if meta.Storage.BudgetBytes != 1024*1024*1024 || meta.DBSoftLimit != 700*1024*1024 {
		t.Fatalf("default storage budgets wrong: %+v soft=%d", meta.Storage, meta.DBSoftLimit)
	}
}