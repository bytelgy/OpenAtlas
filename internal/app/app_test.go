package app

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"openatlas/internal/classifier"
	"openatlas/internal/database"
	"openatlas/internal/github"
	"openatlas/internal/model"
	"openatlas/internal/server"
)

func appTestWebFS() fstest.MapFS {
	return fstest.MapFS{
		"index.html":    &fstest.MapFile{Data: []byte("<!doctype html><html><body><div id=\"app\"></div><script type=\"module\" src=\"/assets/app.js\"></script></body></html>")},
		"assets/app.js": &fstest.MapFile{Data: []byte("console.log('openatlas')")},
	}
}

func syntheticSeed(t *testing.T) {
	t.Helper()
	sf := SeedFile{
		Version: 1, GeneratedAt: "2026-12-24T00:00:00Z", Queries: []string{"test"},
		Repos: []model.RawRepo{
			{ID: 101, FullName: "acme/alpha", Owner: "acme", Name: "alpha", Description: "MCP server alpha", HTMLURL: "https://github.com/acme/alpha", Language: "Go", Topics: []string{"mcp"}, Stars: 500, GitHubPushed: "2026-12-20T00:00:00Z"},
			{ID: 102, FullName: "acme/beta", Owner: "acme", Name: "beta", Description: "developer tool beta", HTMLURL: "https://github.com/acme/beta", Language: "Rust", Topics: []string{"cli"}, Stars: 200, GitHubPushed: "2026-12-21T00:00:00Z"},
		},
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if err := json.NewEncoder(zw).Encode(sf); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	orig := seedGZ
	seedGZ = buf.Bytes()
	t.Cleanup(func() { seedGZ = orig })
}

func waitCond(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if cond() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for %s", desc)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

var noRedirectClient = &http.Client{
	Timeout:       5 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func httpDo(t *testing.T, client *http.Client, method, u string, body []byte, headers map[string]string) (int, http.Header, []byte) {
	t.Helper()
	if client == nil {
		client = noRedirectClient
	}
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, u, rdr)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		if k == "Host" {
			req.Host = v
		} else {
			req.Header.Set(k, v)
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, u, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, data
}

func TestDecodeSeedAndBootstrap(t *testing.T) {
	syntheticSeed(t)
	dir := t.TempDir()
	store, err := database.Open(filepath.Join(dir, "seed.db"), "")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if n, _, err := store.CountRepos(); err != nil || n != 0 {
		t.Fatalf("fresh db count=%d err=%v", n, err)
	}
	created, err := BootstrapSeed(store)
	if err != nil || created != 2 {
		t.Fatalf("BootstrapSeed created=%d err=%v, want 2", created, err)
	}
	// Second call is a no-op because DB is no longer empty.
	created, err = BootstrapSeed(store)
	if err != nil || created != 0 {
		t.Fatalf("second BootstrapSeed created=%d err=%v, want 0", created, err)
	}
	n, fav, _ := store.CountRepos()
	if n != 2 || fav != 0 {
		t.Fatalf("count=%d fav=%d", n, fav)
	}
	// DecodeSeed rejects malformed input.
	if _, err := DecodeSeed(nil); err == nil {
		t.Fatal("empty seed must fail")
	}
	if _, err := DecodeSeed([]byte("not gzip")); err == nil {
		t.Fatal("invalid gzip must fail")
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, _ = zw.Write([]byte(`{"version":99,"repos":[]}`))
	_ = zw.Close()
	if _, err := DecodeSeed(buf.Bytes()); err == nil {
		t.Fatal("unsupported seed version must fail")
	}
}

func TestEmbeddedSeedIsPopulated(t *testing.T) {
	sf, err := DecodeSeed(seedGZ)
	if err != nil {
		t.Fatalf("embedded seed invalid (still placeholder?): %v", err)
	}
	if len(sf.Repos) < 3000 {
		t.Fatalf("embedded seed has only %d repos; expected the refreshed full-domain catalog", len(sf.Repos))
	}
	if len(seedGZ) < 1000 {
		t.Fatalf("embedded seed gzip suspiciously small: %d bytes", len(seedGZ))
	}
	if sf.GeneratedAt == "" || len(sf.Queries) == 0 {
		t.Fatalf("seed metadata missing: generated_at=%q queries=%d", sf.GeneratedAt, len(sf.Queries))
	}
	if len(sf.DomainQueries) != len(github.DefaultQueries()) || len(sf.Domains) != len(github.Domains) {
		t.Fatalf("seed query plan mismatch: queries=%d domains=%d want %d/%d",
			len(sf.DomainQueries), len(sf.Domains), len(github.DefaultQueries()), len(github.Domains))
	}
	if sf.DomainQueriesVer != github.DomainQueriesVersion {
		t.Fatalf("seed domain query version=%q want %q", sf.DomainQueriesVer, github.DomainQueriesVersion)
	}
	for _, d := range sf.Domains {
		if d.ID == "" || d.Queries <= 0 || d.Repos <= 0 {
			t.Fatalf("seed domain missing coverage: %+v", d)
		}
		if d.Category != "" && !classifier.ValidCategory(d.Category) {
			t.Fatalf("seed domain %s references unknown category %q", d.ID, d.Category)
		}
	}
	ids := map[int64]bool{}
	for _, r := range sf.Repos {
		if r.ID <= 0 || !model.ValidGitHubURL(r.HTMLURL) || r.FullName == "" {
			t.Fatalf("invalid repo in embedded seed: id=%d full_name=%q url=%q", r.ID, r.FullName, r.HTMLURL)
		}
		if ids[r.ID] {
			t.Fatalf("duplicate repo id %d in embedded seed", r.ID)
		}
		ids[r.ID] = true
	}
	if n, _, err := SeedInfo(); err != nil || n != len(sf.Repos) {
		t.Fatalf("SeedInfo count=%d err=%v", n, err)
	}
}

func TestRunLocalLifecycleAndWebShutdown(t *testing.T) {
	syntheticSeed(t)
	dir := t.TempDir()
	done := make(chan error, 1)
	go func() {
		done <- RunLocal(LocalOptions{
			DataDir: dir, Port: -1, Version: "1.0.0-test",
			NoBrowser: true, DisableTray: true, DisableScheduler: true, WebFS: appTestWebFS(),
		})
	}()
	runtimePath := filepath.Join(dir, "runtime.json")
	var rt *RuntimeInfo
	waitCond(t, 8*time.Second, "runtime.json", func() bool {
		select {
		case err := <-done:
			t.Fatalf("RunLocal exited early: %v", err)
		default:
		}
		info, err := readRuntimeFile(runtimePath)
		if err != nil || info.BaseURL == "" || info.Addr == "" || info.ControlToken == "" {
			return false
		}
		rt = info
		return true
	})
	if rt.Version != "1.0.0-test" || rt.PID != os.Getpid() || !strings.HasPrefix(rt.Addr, "127.0.0.1:") {
		t.Fatalf("runtime info wrong: %+v", rt)
	}
	rawRuntime, _ := os.ReadFile(runtimePath)
	if strings.Contains(string(rawRuntime), "/auth/local?token=") || strings.Contains(string(rawRuntime), "launch") {
		t.Fatalf("runtime.json must not persist a launch token/URL: %s", rawRuntime)
	}
	loginURL, err := reopenExistingInstance(rt)
	if err != nil || !strings.HasPrefix(loginURL, rt.BaseURL+"/auth/local?token=") {
		t.Fatalf("reopenExistingInstance url=%q err=%v", loginURL, err)
	}
	// DB and seed bootstrap.
	if _, err := os.Stat(filepath.Join(dir, "openatlas.db")); err != nil {
		t.Fatalf("db missing: %v", err)
	}

	// Unauthenticated static page still loads (frontend shows login), API is protected.
	status, _, _ := httpDo(t, nil, "GET", "http://"+rt.Addr+"/", nil, nil)
	if status != 200 {
		t.Fatalf("GET / status=%d", status)
	}
	status, _, _ = httpDo(t, nil, "GET", "http://"+rt.Addr+"/api/meta", nil, nil)
	if status != 401 {
		t.Fatalf("unauth meta status=%d, want 401", status)
	}

	// Launch URL exchanges the one-time token for a session cookie and redirects to /.
	status, hdr, body := httpDo(t, nil, "GET", loginURL, nil, nil)
	if status != 302 || hdr.Get("Location") != "/" {
		t.Fatalf("launch URL status=%d location=%q body=%s", status, hdr.Get("Location"), body)
	}
	var cookieVal string
	for _, c := range hdr["Set-Cookie"] {
		if strings.HasPrefix(c, "oa_session=") {
			cookieVal = strings.SplitN(c, ";", 2)[0]
		}
	}
	if cookieVal == "" {
		t.Fatalf("launch URL did not set session cookie")
	}
	// The one-time launch token must be rejected when replayed.
	status, _, _ = httpDo(t, nil, "GET", loginURL, nil, nil)
	if status != 401 {
		t.Fatalf("replayed one-time launch URL status=%d, want 401", status)
	}
	// Wrong token rejected.
	status, _, _ = httpDo(t, nil, "GET", "http://"+rt.Addr+"/auth/local?token=wrong", nil, nil)
	if status != 401 {
		t.Fatalf("wrong token status=%d", status)
	}

	// Session + meta + seeded data.
	status, _, body = httpDo(t, nil, "GET", "http://"+rt.Addr+"/api/auth/session", nil, map[string]string{"Cookie": cookieVal})
	if status != 200 {
		t.Fatalf("session status=%d body=%s", status, body)
	}
	var sess map[string]any
	_ = json.Unmarshal(body, &sess)
	csrf, _ := sess["csrf_token"].(string)
	if sess["user"] != "local" || sess["role"] != "owner" || len(csrf) != 64 {
		t.Fatalf("session payload=%v", sess)
	}
	status, _, body = httpDo(t, nil, "GET", "http://"+rt.Addr+"/api/meta", nil, map[string]string{"Cookie": cookieVal})
	if status != 200 {
		t.Fatalf("meta status=%d body=%s", status, body)
	}
	var meta model.Meta
	_ = json.Unmarshal(body, &meta)
	if meta.TotalRepos != 2 || meta.Mode != "local" || !meta.Features.LocalShutdown || meta.Version != "1.0.0-test" {
		t.Fatalf("meta=%+v", meta)
	}
	status, _, body = httpDo(t, nil, "GET", "http://"+rt.Addr+"/api/repos", nil, map[string]string{"Cookie": cookieVal})
	if status != 200 {
		t.Fatalf("repos status=%d body=%s", status, body)
	}
	var rl model.RepoList
	_ = json.Unmarshal(body, &rl)
	if rl.Total != 2 {
		t.Fatalf("seeded repos total=%d, want 2", rl.Total)
	}

	// Web shutdown: 202 then process loop exits cleanly.
	status, _, body = httpDo(t, nil, "POST", "http://"+rt.Addr+"/api/app/shutdown", nil, map[string]string{"Cookie": cookieVal, "X-CSRF-Token": csrf})
	if status != 202 {
		t.Fatalf("shutdown status=%d body=%s", status, body)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("RunLocal returned error: %v", err)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("RunLocal did not exit after shutdown")
	}
	if _, err := os.Stat(runtimePath); !os.IsNotExist(err) {
		t.Fatalf("runtime.json should be removed on exit, err=%v", err)
	}
	if conn, err := net.DialTimeout("tcp", rt.Addr, 300*time.Millisecond); err == nil {
		conn.Close()
		t.Fatalf("port %s still accepting connections after shutdown", rt.Addr)
	}
	logBytes, err := os.ReadFile(filepath.Join(dir, "logs", "openatlas.log"))
	if err != nil {
		t.Fatalf("log file missing: %v", err)
	}
	logText := string(logBytes)
	for _, want := range []string{"openatlas local starting", "openatlas local listening", "bootstrap seed loaded: 2", "reason=web", "openatlas local stopped"} {
		if !strings.Contains(logText, want) {
			t.Errorf("log missing %q", want)
		}
	}
	if strings.Contains(logText, "token=") {
		t.Errorf("log must never contain the launch token")
	}
}

func TestRunLocalPortFallbackSecondInstanceAndExitAfter(t *testing.T) {
	syntheticSeed(t)
	// Occupy a loopback port with a plain listener, then ask RunLocal for that same port.
	busy, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	busyPort := busy.Addr().(*net.TCPAddr).Port

	dir := t.TempDir()
	done := make(chan error, 1)
	go func() {
		done <- RunLocal(LocalOptions{
			DataDir: dir, Port: busyPort, NoBrowser: true, DisableTray: true, DisableScheduler: true, WebFS: appTestWebFS(),
		})
	}()
	rtPath := filepath.Join(dir, "runtime.json")
	var rt *RuntimeInfo
	waitCond(t, 8*time.Second, "runtime.json (fallback)", func() bool {
		select {
		case err := <-done:
			t.Fatalf("RunLocal exited early: %v", err)
		default:
		}
		info, err := readRuntimeFile(rtPath)
		if err != nil || info.Addr == "" {
			return false
		}
		rt = info
		return true
	})
	if _, p, _ := net.SplitHostPort(rt.Addr); p == "" || p == itoaTest(busyPort) {
		t.Fatalf("expected ephemeral fallback port, got addr=%s (busy port %d)", rt.Addr, busyPort)
	}
	if !strings.HasPrefix(rt.Addr, "127.0.0.1:") {
		t.Fatalf("local listener must be loopback-only, got %s", rt.Addr)
	}
	status, _, _ := httpDo(t, nil, "GET", "http://"+rt.Addr+"/api/health", nil, nil)
	if status != 200 {
		t.Fatalf("health on fallback port status=%d", status)
	}

	// Second instance with the same data dir reuses the first instance and exits cleanly.
	secondDone := make(chan error, 1)
	go func() {
		secondDone <- RunLocal(LocalOptions{
			DataDir: dir, Port: -1, NoBrowser: true, DisableTray: true, DisableScheduler: true, WebFS: appTestWebFS(),
		})
	}()
	select {
	case err := <-secondDone:
		if err != nil {
			t.Fatalf("second instance returned error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("second instance did not exit promptly")
	}
	// First instance still alive and serving.
	if status, _, _ := httpDo(t, nil, "GET", "http://"+rt.Addr+"/api/health", nil, nil); status != 200 {
		t.Fatalf("first instance unhealthy after second launch: %d", status)
	}

	// Stop the first instance via a fresh one-time launch token + shutdown API.
	freshURL, err := reopenExistingInstance(rt)
	if err != nil {
		t.Fatalf("reopen after second instance: %v", err)
	}
	status, hdr, _ := httpDo(t, nil, "GET", freshURL, nil, nil)
	if status != 302 {
		t.Fatalf("re-auth status=%d", status)
	}
	var cookieVal string
	for _, c := range hdr["Set-Cookie"] {
		if strings.HasPrefix(c, "oa_session=") {
			cookieVal = strings.SplitN(c, ";", 2)[0]
		}
	}
	_, _, sbody := httpDo(t, nil, "GET", "http://"+rt.Addr+"/api/auth/session", nil, map[string]string{"Cookie": cookieVal})
	var sess map[string]any
	_ = json.Unmarshal(sbody, &sess)
	csrf, _ := sess["csrf_token"].(string)
	status, _, _ = httpDo(t, nil, "POST", "http://"+rt.Addr+"/api/app/shutdown", nil, map[string]string{"Cookie": cookieVal, "X-CSRF-Token": csrf})
	if status != 202 {
		t.Fatalf("shutdown status=%d", status)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("first instance exit error: %v", err)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("first instance did not stop")
	}

	// ExitAfter hook performs an automatic clean shutdown.
	exitDir := t.TempDir()
	start := time.Now()
	err = RunLocal(LocalOptions{
		DataDir: exitDir, Port: -1, NoBrowser: true, DisableTray: true, DisableScheduler: true,
		WebFS: appTestWebFS(), ExitAfter: 200 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("RunLocal ExitAfter error: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("ExitAfter shutdown took too long: %s", elapsed)
	}
	if _, err := os.Stat(filepath.Join(exitDir, "runtime.json")); !os.IsNotExist(err) {
		t.Fatalf("runtime.json not cleaned after ExitAfter")
	}
	logBytes, _ := os.ReadFile(filepath.Join(exitDir, "logs", "openatlas.log"))
	if !strings.Contains(string(logBytes), "exit_after_hook") {
		t.Errorf("log does not record exit_after_hook")
	}
}

func itoaTest(n int) string {
	if n == 0 {
		return "0"
	}
	var b [12]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

func TestRunServerIntegration(t *testing.T) {
	syntheticSeed(t)
	emptyDir := t.TempDir()
	// Missing auth.json yields an actionable error.
	err := RunServer(ServerOptions{DataDir: emptyDir, Listen: "127.0.0.1:0", WebFS: appTestWebFS(), DisableScheduler: true})
	if err == nil || !strings.Contains(err.Error(), "auth.json") || !strings.Contains(err.Error(), "passwd") {
		t.Fatalf("missing auth error=%v", err)
	}

	dir := t.TempDir()
	pw := "S3cure-Admin-Pass!"
	if err := server.WriteAuthFile(filepath.Join(dir, "auth.json"), "admin", pw); err != nil {
		t.Fatal(err)
	}
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := probe.Addr().String()
	probe.Close()
	cookieSecure := false
	done := make(chan error, 1)
	go func() {
		done <- RunServer(ServerOptions{
			DataDir: dir, Listen: addr, Version: "1.0.0-test", AllowedHosts: []string{"atlas.test"},
			WebFS: appTestWebFS(), DisableScheduler: true, CookieSecure: &cookieSecure,
			ExitAfter: 4 * time.Second,
		})
	}()
	base := "http://" + addr
	waitCond(t, 6*time.Second, "server health", func() bool {
		select {
		case err := <-done:
			t.Fatalf("RunServer exited early: %v", err)
		default:
		}
		resp, err := (&http.Client{Timeout: 300 * time.Millisecond}).Get(base + "/api/health")
		if err != nil {
			return false
		}
		resp.Body.Close()
		return resp.StatusCode == 200
	})

	// Host allowlist enforced in server mode.
	status, _, _ := httpDo(t, nil, "GET", base+"/api/health", nil, map[string]string{"Host": "evil.test"})
	if status != 403 {
		t.Fatalf("server mode accepted unlisted Host: %d", status)
	}
	status, _, _ = httpDo(t, nil, "GET", base+"/api/health", nil, map[string]string{"Host": "atlas.test"})
	if status != 200 {
		t.Fatalf("server mode rejected allowlisted Host: %d", status)
	}

	jar, _ := cookiejar.New(nil)
	jarClient := &http.Client{Jar: jar, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	status, _, _ = httpDo(t, jarClient, "GET", base+"/api/repos", nil, nil)
	if status != 401 {
		t.Fatalf("server unauth repos status=%d", status)
	}
	status, _, body := httpDo(t, jarClient, "POST", base+"/api/auth/login", []byte(`{"username":"admin","password":"`+pw+`"}`), nil)
	if status != 200 {
		t.Fatalf("server login status=%d body=%s", status, body)
	}
	var lr map[string]any
	_ = json.Unmarshal(body, &lr)
	csrf, _ := lr["csrf_token"].(string)
	status, _, body = httpDo(t, jarClient, "GET", base+"/api/meta", nil, nil)
	if status != 200 {
		t.Fatalf("server meta status=%d body=%s", status, body)
	}
	var meta model.Meta
	_ = json.Unmarshal(body, &meta)
	if meta.Mode != "server" || meta.Features.LocalShutdown || !meta.Features.CanSync || meta.TotalRepos != 2 {
		t.Fatalf("server meta=%+v", meta)
	}
	status, _, _ = httpDo(t, jarClient, "POST", base+"/api/app/shutdown", nil, map[string]string{"X-CSRF-Token": csrf})
	if status != 403 {
		t.Fatalf("server mode shutdown endpoint status=%d, want 403", status)
	}
	// Server endpoint hides local token exchange.
	status, _, _ = httpDo(t, nil, "GET", base+"/auth/local?token=x", nil, nil)
	if status != 404 {
		t.Fatalf("server /auth/local status=%d, want 404", status)
	}

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("RunServer exit error: %v", err)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("RunServer did not exit via ExitAfter hook")
	}
	logBytes, err := os.ReadFile(filepath.Join(dir, "logs", "openatlas.log"))
	if err != nil {
		t.Fatalf("server log missing: %v", err)
	}
	if !strings.Contains(string(logBytes), "openatlas server stopped") || strings.Contains(string(logBytes), pw) {
		t.Fatalf("server log content unexpected (missing stop marker or leaked password)")
	}
	if _, err := os.Stat(filepath.Join(dir, "auth.json")); err != nil {
		t.Fatalf("auth.json missing: %v", err)
	}
}

func TestRunMaintenance(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "openatlas.db")
	store, err := database.Open(dbPath, filepath.Join(dir, "backups"))
	if err != nil {
		t.Fatal(err)
	}
	raws := []model.RawRepo{
		{ID: 1, FullName: "a/one", Owner: "a", Name: "one", Description: "one", HTMLURL: "https://github.com/a/one", Language: "Go", Stars: 10, GitHubPushed: "2026-01-01T00:00:00Z"},
		{ID: 2, FullName: "a/two", Owner: "a", Name: "two", Description: "two", HTMLURL: "https://github.com/a/two", Language: "Go", Stars: 20, GitHubPushed: "2026-01-01T00:00:00Z"},
		{ID: 3, FullName: "a/three", Owner: "a", Name: "three", Description: "three", HTMLURL: "https://github.com/a/three", Language: "Go", Stars: 30, GitHubPushed: "2026-01-01T00:00:00Z"},
	}
	if _, _, err := store.UpsertRepos(raws); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetFavorite(1, true); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for i := 0; i < 55; i++ {
		if _, err := store.StartSyncRun("manual", 1, now); err != nil {
			t.Fatal(err)
		}
	}
	_ = store.Close()

	res, err := RunMaintenance(MaintOptions{
		DataDir: dir, PruneSync: true, Trim: true, MaxRepos: 2, Vacuum: true,
		Backup: true, BackupKeep: 2, RebuildFTS: true, Integrity: true, Optimize: true,
	})
	if err != nil {
		t.Fatalf("RunMaintenance: %v", err)
	}
	if res.TotalRepos != 2 || res.FavoriteCount != 1 {
		t.Fatalf("counts after maint total=%d fav=%d", res.TotalRepos, res.FavoriteCount)
	}
	if res.SyncRunsPruned != 5 || res.ReposTrimmed != 1 || !res.Vacuumed || !res.FTSRebuilt || res.FTSStale != 0 || res.Integrity != "ok" {
		t.Fatalf("maint result=%+v", res)
	}
	if res.DBBytesBefore <= 0 || res.DBBytesAfter <= 0 || res.BackupFile == "" {
		t.Fatalf("bytes/backup fields missing: %+v", res)
	}
	if _, err := os.Stat(res.BackupFile); err != nil {
		t.Fatalf("backup file missing: %v", err)
	}
	// Favorite must survive trimming even though it has the fewest stars.
	store2, err := database.Open(dbPath, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store2.GetRepo(1); err != nil {
		t.Fatalf("favorite trimmed: %v", err)
	}
	total, fav, _ := store2.CountRepos()
	_ = store2.Close()
	if total != 2 || fav != 1 {
		t.Fatalf("reopened counts total=%d fav=%d", total, fav)
	}
	// Missing DB is an explicit error.
	if _, err := RunMaintenance(MaintOptions{DataDir: t.TempDir()}); err == nil {
		t.Fatal("expected error for missing database")
	}
}

func TestRuntimeFileAndConfigHelpers(t *testing.T) {
	dir := t.TempDir()
	rtPath := filepath.Join(dir, "runtime.json")
	info := RuntimeInfo{PID: 4242, BaseURL: "http://127.0.0.1:38124", Addr: "127.0.0.1:38124", Version: "x", StartedAt: "2026-12-24T00:00:00Z", ControlToken: "control-token-value"}
	if err := writeRuntimeFile(rtPath, info); err != nil {
		t.Fatal(err)
	}
	got, err := readRuntimeFile(rtPath)
	if err != nil || *got != info {
		t.Fatalf("roundtrip got=%+v err=%v", got, err)
	}
	removeRuntimeIfOwned(rtPath, 9999)
	if _, err := os.Stat(rtPath); err != nil {
		t.Fatalf("runtime removed by non-owner")
	}
	removeRuntimeIfOwned(rtPath, 4242)
	if _, err := os.Stat(rtPath); !os.IsNotExist(err) {
		t.Fatalf("runtime not removed by owner")
	}
	// Runtime file must not be world-readable where POSIX perms apply.
	if os.PathSeparator != '\\' {
		_ = writeRuntimeFile(rtPath, info)
		if st, err := os.Stat(rtPath); err == nil && st.Mode().Perm()&0o077 != 0 {
			t.Errorf("runtime.json permissions too open: %v", st.Mode().Perm())
		}
	}
	// Budget defaults and env parsing.
	if tb, sb := resolveStorageBudget(); tb != 1024*1024*1024 || sb != 700*1024*1024 {
		t.Errorf("default budget total=%d soft=%d", tb, sb)
	}
	t.Setenv("OPENATLAS_TOTAL_BUDGET_MB", "8")
	t.Setenv("OPENATLAS_DB_SOFT_LIMIT_MB", "99")
	if tb, sb := resolveStorageBudget(); tb != 8*1024*1024 || sb != 8*1024*1024 {
		t.Errorf("budget env clamp total=%d soft=%d", tb, sb)
	}
	t.Setenv("OPENATLAS_TOTAL_BUDGET_MB", "0")
	t.Setenv("OPENATLAS_DB_SOFT_LIMIT_MB", "-5")
	if tb, sb := resolveStorageBudget(); tb != 1024*1024*1024 || sb != 700*1024*1024 {
		t.Errorf("invalid budget env should fall back: total=%d soft=%d", tb, sb)
	}

	if resolveVersion("") != Version || resolveVersion(" v2 ") != " v2 " {
		t.Errorf("resolveVersion wrong")
	}
	t.Setenv("OPENATLAS_REFRESH_HOURS", "24")
	if got := resolveRefresh(0); got != 24*time.Hour {
		t.Errorf("resolveRefresh env=%s", got)
	}
	t.Setenv("OPENATLAS_REFRESH_HOURS", "bad")
	if got := resolveRefresh(0); got != DefaultRefresh {
		t.Errorf("resolveRefresh bad env=%s", got)
	}
	if got := resolveRefresh(10 * time.Second); got != MinRefresh {
		t.Errorf("resolveRefresh clamp min=%s", got)
	}
	if got := resolveRefresh(1000 * time.Hour); got != MaxRefresh {
		t.Errorf("resolveRefresh clamp max=%s", got)
	}
	t.Setenv("GITHUB_TOKEN", "gh-from-env")
	t.Setenv("GH_TOKEN", "gh-fallback")
	if got := resolveGitHubToken("explicit"); got != "explicit" {
		t.Errorf("token explicit precedence wrong")
	}
	if got := resolveGitHubToken(""); got != "gh-from-env" {
		t.Errorf("token env precedence wrong")
	}
	t.Setenv("GITHUB_TOKEN", "")
	if got := resolveGitHubToken(""); got != "gh-fallback" {
		t.Errorf("token fallback wrong")
	}
	custom := t.TempDir()
	t.Setenv("OPENATLAS_DATA_DIR", custom)
	if got := DefaultDataDir(server.ModeServer); got != custom {
		t.Errorf("OPENATLAS_DATA_DIR override not honored: %q", got)
	}
	if got := DefaultDataDir(""); got == "" {
		t.Errorf("DefaultDataDir empty")
	}
	tok1, err := newLaunchToken()
	if err != nil || len(tok1) != 43 {
		t.Fatalf("launch token len=%d err=%v", len(tok1), err)
	}
	tok2, _ := newLaunchToken()
	if tok1 == tok2 {
		t.Fatalf("launch tokens not random")
	}
}