package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"openatlas/internal/collector"
	"openatlas/internal/database"
	"openatlas/internal/github"
	"openatlas/internal/model"
	"openatlas/web"
)

func collectorOptionsForTest(query, backupDir string) collector.Options {
	return collector.Options{
		Queries:       []github.SearchQuery{{ID: query, Query: query}},
		MaxRepos:      50000,
		DBSoftLimit:   700 * 1024 * 1024,
		BackupDir:     backupDir,
		BackupKeep:    3,
		SyncKeep:      50,
		MaxRateRetry:  1,
		MaxOtherRetry: 0,
		PerPage:       100,
		Logger:        log.New(io.Discard, "", 0),
		Sleep:         func(ctx context.Context, d time.Duration) error { return nil },
	}
}

func mapWebFS() fs.FS {
	return fstest.MapFS{
		"index.html":     &fstest.MapFile{Data: []byte("<!doctype html><html><body><div id=\"app\"></div><script type=\"module\" src=\"/assets/app.js\"></script></body></html>")},
		"assets/app.js":  &fstest.MapFile{Data: []byte("console.log('openatlas')")},
		"assets/app.css": &fstest.MapFile{Data: []byte("body{color:#111}")},
		"favicon.svg":    &fstest.MapFile{Data: []byte("<svg xmlns=\"http://www.w3.org/2000/svg\"></svg>")},
	}
}

func testRawRepos() []model.RawRepo {
	return []model.RawRepo{
		{ID: 1, FullName: "acme/vision-kit", Owner: "acme", Name: "vision-kit", Description: "机器视觉工具箱", HTMLURL: "https://github.com/acme/vision-kit", Language: "Go", Topics: []string{"computer-vision"}, Stars: 500, GitHubPushed: "2026-12-20T00:00:00Z", GitHubUpdated: "2026-12-20T00:00:00Z"},
		{ID: 2, FullName: "acme/mcp-db", Owner: "acme", Name: "mcp-db", Description: "MCP server for databases", HTMLURL: "https://github.com/acme/mcp-db", Language: "TypeScript", Topics: []string{"mcp", "database"}, Stars: 1200, GitHubPushed: "2026-12-23T00:00:00Z", GitHubUpdated: "2026-12-23T00:00:00Z"},
		{ID: 3, FullName: "acme/k8s-ops", Owner: "acme", Name: "k8s-ops", Description: "Kubernetes deployment operator", HTMLURL: "https://github.com/acme/k8s-ops", Language: "Go", Topics: []string{"kubernetes"}, Stars: 300, GitHubPushed: "2026-12-22T00:00:00Z", GitHubUpdated: "2026-12-22T00:00:00Z"},
	}
}

type testEnv struct {
	srv    *Server
	ts     *httptest.Server
	client *http.Client
	store  *database.Store
	dir    string
}

func newTestEnv(t *testing.T, mode string, mutate func(cfg *Config), raws []model.RawRepo) *testEnv {
	t.Helper()
	dir := t.TempDir()
	store, err := database.Open(filepath.Join(dir, "openatlas.db"), filepath.Join(dir, "backups"))
	if err != nil {
		t.Fatal(err)
	}
	if len(raws) > 0 {
		if _, _, err := store.UpsertRepos(raws); err != nil {
			t.Fatal(err)
		}
	}
	cfg := Config{
		Mode: mode, Version: "1.0.0-rc2", WebFS: mapWebFS(),
		LocalToken: "test-launch-token-123",
		Logger:     log.New(io.Discard, "", 0),
		Now:        func() time.Time { return time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC) },
	}
	if mode == ModeServer {
		hash, err := HashPassword("S3cure-Admin-Pass!")
		if err != nil {
			t.Fatal(err)
		}
		cfg.Auth = &AuthConfig{Version: 1, Username: "admin", PasswordHash: hash, CreatedAt: "2026-12-24T00:00:00Z"}
		cfg.CookieSecure = true
	}
	if mutate != nil {
		mutate(&cfg)
	}
	srv, err := New(cfg, store)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv)
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	t.Cleanup(func() {
		ts.Close()
		srv.Close()
		_ = store.Close()
	})
	return &testEnv{srv: srv, ts: ts, client: client, store: store, dir: dir}
}

func (e *testEnv) do(t *testing.T, client *http.Client, method, path string, body []byte, headers map[string]string) (int, http.Header, []byte) {
	t.Helper()
	if client == nil {
		client = e.client
	}
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, e.ts.URL+path, rdr)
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
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, data
}

func (e *testEnv) session(t *testing.T, user, role string) *Session {
	t.Helper()
	sess, err := e.srv.Sessions().Create(user, role)
	if err != nil {
		t.Fatal(err)
	}
	return sess
}

func authHdr(sess *Session, csrf bool) map[string]string {
	h := map[string]string{"Cookie": CookieName + "=" + sess.ID}
	if csrf {
		h["X-CSRF-Token"] = sess.CSRF
	}
	return h
}

func decodeErr(t *testing.T, body []byte) apiErrorBody {
	t.Helper()
	var eb apiErrorBody
	if err := json.Unmarshal(body, &eb); err != nil {
		t.Fatalf("error body is not JSON: %s", string(body))
	}
	if eb.Error.Code == "" || eb.Error.Message == "" {
		t.Fatalf("error body missing fields: %+v", eb)
	}
	return eb
}

func TestNewValidation(t *testing.T) {
	dir := t.TempDir()
	store, err := database.Open(filepath.Join(dir, "x.db"), "")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := New(Config{Mode: ModeLocal, LocalToken: "x"}, nil); err == nil {
		t.Fatal("nil store must fail")
	}
	if _, err := New(Config{Mode: "weird", LocalToken: "x"}, store); err == nil {
		t.Fatal("unknown mode must fail")
	}
	if _, err := New(Config{Mode: ModeLocal}, store); err == nil {
		t.Fatal("local without token must fail")
	}
	if _, err := New(Config{Mode: ModeServer}, store); err != ErrAuthNotConfigured {
		t.Fatalf("server without auth err=%v, want ErrAuthNotConfigured", err)
	}
	s, err := New(Config{Mode: ModeLocal, LocalToken: "x", Logger: log.New(io.Discard, "", 0)}, store)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if s.cfg.Version != "1.0.0-rc2" || s.cfg.SessionTTL != 24*time.Hour || s.cfg.RefreshInterval != 12*time.Hour || s.cfg.DBSoftLimit != 700*1024*1024 || s.cfg.TotalBudget != 1024*1024*1024 || s.cfg.MaxRepos != database.DefaultMaxRepos {
		t.Fatalf("defaults wrong: %+v", s.cfg)
	}
}

func TestHealthSecurityHeadersAndRouting(t *testing.T) {
	e := newTestEnv(t, ModeLocal, nil, nil)

	status, hdr, body := e.do(t, nil, "GET", "/api/health", nil, nil)
	if status != 200 {
		t.Fatalf("health status=%d body=%s", status, body)
	}
	if ct := hdr.Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Fatalf("health content-type=%q", ct)
	}
	if hdr.Get("Cache-Control") != "no-store" {
		t.Fatalf("api cache-control=%q", hdr.Get("Cache-Control"))
	}
	var health map[string]any
	_ = json.Unmarshal(body, &health)
	if health["status"] != "ok" || health["service"] != "openatlas" || health["version"] != "1.0.0-rc2" || health["time"] != "2026-12-24T12:00:00Z" {
		t.Fatalf("health body=%v", health)
	}
	csp := hdr.Get("Content-Security-Policy")
	for _, want := range []string{"default-src 'self'", "script-src 'self'", "style-src 'self' 'unsafe-inline'", "frame-ancestors 'none'", "base-uri 'self'", "form-action 'self'"} {
		if !strings.Contains(csp, want) {
			t.Errorf("CSP missing %q: %q", want, csp)
		}
	}
	if strings.Contains(csp, "script-src 'self' 'unsafe-inline'") {
		t.Errorf("CSP must not allow inline scripts")
	}
	if hdr.Get("X-Content-Type-Options") != "nosniff" || hdr.Get("X-Frame-Options") != "DENY" || hdr.Get("Referrer-Policy") != "no-referrer" {
		t.Errorf("security headers missing: %v", hdr)
	}
	if hdr.Get("Strict-Transport-Security") != "" {
		t.Errorf("local mode should not send HSTS")
	}
	if hdr.Get("Cross-Origin-Opener-Policy") != "same-origin" || hdr.Get("Cross-Origin-Resource-Policy") != "same-origin" {
		t.Errorf("COOP/CORP missing")
	}

	// Server mode adds HSTS.
	se := newTestEnv(t, ModeServer, nil, nil)
	_, shdr, _ := se.do(t, nil, "GET", "/api/health", nil, nil)
	if shdr.Get("Strict-Transport-Security") != "max-age=31536000" {
		t.Errorf("server mode missing HSTS")
	}

	// Method not allowed.
	status, hdr, body = e.do(t, nil, "POST", "/api/health", nil, nil)
	if status != 405 || hdr.Get("Allow") != "GET" {
		t.Fatalf("health POST status=%d allow=%q", status, hdr.Get("Allow"))
	}
	if eb := decodeErr(t, body); eb.Error.Code != "method_not_allowed" {
		t.Fatalf("code=%q", eb.Error.Code)
	}

	// Unknown API routes are JSON 404; unknown auth path JSON 404; HTML SPA fallback otherwise.
	status, _, body = e.do(t, nil, "GET", "/api/does-not-exist", nil, nil)
	if status != 404 || decodeErr(t, body).Error.Code != "not_found" {
		t.Fatalf("unknown api status=%d", status)
	}
	status, _, body = e.do(t, nil, "GET", "/api", nil, nil)
	if status != 404 || decodeErr(t, body).Error.Code != "not_found" {
		t.Fatalf("/api status=%d body=%s", status, body)
	}
	status, _, body = e.do(t, nil, "GET", "/auth/other", nil, nil)
	if status != 404 || decodeErr(t, body).Error.Code != "not_found" {
		t.Fatalf("/auth/other status=%d", status)
	}

	// Static files and caching.
	status, hdr, body = e.do(t, nil, "GET", "/", nil, nil)
	if status != 200 || !strings.HasPrefix(hdr.Get("Content-Type"), "text/html") || hdr.Get("Cache-Control") != "no-cache" || !strings.Contains(string(body), "id=\"app\"") {
		t.Fatalf("index status=%d ct=%q cc=%q", status, hdr.Get("Content-Type"), hdr.Get("Cache-Control"))
	}
	if hdr.Get("Content-Security-Policy") == "" {
		t.Errorf("static response missing CSP")
	}
	status, hdr, body = e.do(t, nil, "GET", "/assets/app.js", nil, nil)
	if status != 200 || !strings.HasPrefix(hdr.Get("Content-Type"), "text/javascript") || hdr.Get("Cache-Control") != "public, max-age=31536000, immutable" || string(body) != "console.log('openatlas')" {
		t.Fatalf("asset status=%d ct=%q cc=%q body=%q", status, hdr.Get("Content-Type"), hdr.Get("Cache-Control"), body)
	}
	status, _, body = e.do(t, nil, "GET", "/assets/missing.js", nil, nil)
	if status != 404 || decodeErr(t, body).Error.Code != "not_found" {
		t.Fatalf("missing asset status=%d body=%s", status, body)
	}
	status, hdr, _ = e.do(t, nil, "GET", "/favicon.svg", nil, nil)
	if status != 200 || hdr.Get("Content-Type") != "image/svg+xml" {
		t.Fatalf("favicon status=%d ct=%q", status, hdr.Get("Content-Type"))
	}
	status, hdr, body = e.do(t, nil, "GET", "/repos/some/client/route", nil, nil)
	if status != 200 || hdr.Get("Cache-Control") != "no-cache" || !strings.Contains(string(body), "id=\"app\"") {
		t.Fatalf("SPA fallback status=%d cc=%q", status, hdr.Get("Cache-Control"))
	}
	status, hdr, body = e.do(t, nil, "HEAD", "/assets/app.js", nil, nil)
	if status != 200 || hdr.Get("Content-Length") == "" || len(body) != 0 {
		t.Fatalf("HEAD asset status=%d cl=%q len=%d", status, hdr.Get("Content-Length"), len(body))
	}
	status, hdr, _ = e.do(t, nil, "POST", "/some/path", nil, nil)
	if status != 405 || hdr.Get("Allow") != "GET, HEAD" {
		t.Fatalf("POST static status=%d allow=%q", status, hdr.Get("Allow"))
	}
	// API is never served by SPA fallback when unauthenticated.
	status, _, body = e.do(t, nil, "GET", "/api/repos", nil, nil)
	if status != 401 || decodeErr(t, body).Error.Code != "unauthenticated" {
		t.Fatalf("unauthenticated /api/repos status=%d body=%s", status, body)
	}
}

func TestHostAndOriginChecks(t *testing.T) {
	le := newTestEnv(t, ModeLocal, nil, testRawRepos())
	for host, want := range map[string]int{
		"127.0.0.1:38124": 200, "localhost:38124": 200, "localhost": 200, "127.0.0.1": 200,
		"evil.com": 403, "127.0.0.1.evil.com": 403, "[::1]:38124": 403, "192.168.1.5:38124": 403,
	} {
		req, _ := http.NewRequest("GET", le.ts.URL+"/api/health", nil)
		req.Host = host
		resp, err := le.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("local Host %q status=%d want %d body=%s", host, resp.StatusCode, want, b)
		}
		if want == 403 && decodeErr(t, b).Error.Code != "forbidden_host" {
			t.Errorf("Host %q error code mismatch", host)
		}
	}

	allowed := []string{"atlas.example.com", "*.internal.example.com"}
	se := newTestEnv(t, ModeServer, func(cfg *Config) {
		cfg.AllowedHosts = allowed
		cfg.TrustProxy = true
		cfg.CookieSecure = false
	}, testRawRepos())
	hostCases := map[string]int{
		"atlas.example.com": 200, "atlas.example.com:443": 200, "sub.internal.example.com": 200, "a.b.internal.example.com:8443": 200,
		"internal.example.com": 403, "badexample.com": 403, "evil.com": 403,
		// Loopback Host remains allowed for in-host health checks; IP literals are NOT
		// allowed once an explicit domain allowlist is configured.
		"127.0.0.1:8080": 200, "10.0.0.5": 403, "localhost": 200,
	}
	for host, want := range hostCases {
		req, _ := http.NewRequest("GET", se.ts.URL+"/api/health", nil)
		req.Host = host
		resp, err := se.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("server Host %q status=%d want %d", host, resp.StatusCode, want)
		}
	}

	// Origin rules on unsafe methods (shutdown is local-only, so use sync start with auth+CSRF).
	sess := le.session(t, "local", "owner")
	baseHdr := func() map[string]string { return authHdr(sess, true) }
	h := baseHdr()
	h["Origin"] = le.ts.URL
	status, _, body := le.do(t, nil, "PUT", "/api/repos/1/favorite", []byte(`{"favorite":false}`), h)
	if status != 200 {
		t.Fatalf("same-origin PUT rejected: %d %s", status, body)
	}
	for _, origin := range []string{"http://evil.com", "null", "https://127.0.0.1:1", "://bad"} {
		h = baseHdr()
		h["Origin"] = origin
		status, _, body := le.do(t, nil, "POST", "/api/repos/1/favorite", []byte(`{"favorite":false}`), h)
		if status != 403 || decodeErr(t, body).Error.Code != "forbidden_origin" {
			t.Errorf("Origin %q status=%d body=%s, want 403 forbidden_origin", origin, status, body)
		}
	}
	h = baseHdr()
	h["Sec-Fetch-Site"] = "cross-site"
	status, _, body = le.do(t, nil, "PUT", "/api/repos/1/favorite", []byte(`{"favorite":false}`), h)
	if status != 403 || decodeErr(t, body).Error.Code != "forbidden_origin" {
		t.Errorf("Sec-Fetch-Site cross-site not rejected: %d", status)
	}
	h = baseHdr()
	h["Sec-Fetch-Site"] = "same-origin"
	status, _, _ = le.do(t, nil, "PUT", "/api/repos/1/favorite", []byte(`{"favorite":false}`), h)
	if status != 200 {
		t.Errorf("Sec-Fetch-Site same-origin rejected: %d", status)
	}

	// Behind a trusted TLS proxy, the public origin is https://<host>, not http.
	proxySess := se.session(t, "admin", "admin")
	h = authHdr(proxySess, true)
	h["Host"] = "atlas.example.com"
	h["Origin"] = "https://atlas.example.com"
	h["X-Forwarded-Proto"] = "https"
	status, _, body = se.do(t, nil, "PUT", "/api/repos/1/favorite", []byte(`{"favorite":true}`), h)
	if status != 200 {
		t.Fatalf("https proxy same-origin rejected: %d %s", status, body)
	}
	h = authHdr(proxySess, true)
	h["Host"] = "atlas.example.com"
	h["Origin"] = "http://atlas.example.com"
	h["X-Forwarded-Proto"] = "https"
	status, _, body = se.do(t, nil, "PUT", "/api/repos/1/favorite", []byte(`{"favorite":true}`), h)
	if status != 403 || decodeErr(t, body).Error.Code != "forbidden_origin" {
		t.Fatalf("scheme downgrade origin accepted: %d %s", status, body)
	}
	// Server-mode cookies default to Secure when CookieSecure is enabled.
	secureEnv := newTestEnv(t, ModeServer, nil, nil)
	status, hdr, _ := secureEnv.do(t, nil, "POST", "/api/auth/login", []byte(`{"username":"admin","password":"S3cure-Admin-Pass!"}`), nil)
	if status != 200 {
		t.Fatalf("secure login status=%d", status)
	}
	secureCookie := ""
	for _, c := range hdr["Set-Cookie"] {
		if strings.HasPrefix(c, CookieName+"=") {
			secureCookie = c
		}
	}
	if !strings.Contains(secureCookie, "Secure") || !strings.Contains(secureCookie, "HttpOnly") || !strings.Contains(secureCookie, "SameSite=Strict") {
		t.Fatalf("default server cookie not hardened: %q", secureCookie)
	}
	if hdr.Get("Strict-Transport-Security") == "" {
		t.Errorf("server login response missing HSTS")
	}
}

func TestLocalAuthFlow(t *testing.T) {
	e := newTestEnv(t, ModeLocal, nil, nil)

	status, hdr, body := e.do(t, nil, "GET", "/auth/local", nil, nil)
	if status != 401 || decodeErr(t, body).Error.Code != "unauthenticated" {
		t.Fatalf("missing token status=%d body=%s", status, body)
	}
	status, _, body = e.do(t, nil, "GET", "/auth/local?token=wrong", nil, nil)
	if status != 401 || decodeErr(t, body).Error.Code != "unauthenticated" {
		t.Fatalf("wrong token status=%d body=%s", status, body)
	}
	status, hdr, body = e.do(t, nil, "GET", "/auth/local?token=test-launch-token-123", nil, nil)
	if status != 302 || hdr.Get("Location") != "/" {
		t.Fatalf("valid token status=%d location=%q body=%s", status, hdr.Get("Location"), body)
	}
	// One-time launch token: replaying the same token must be rejected.
	if status, _, body = e.do(t, nil, "GET", "/auth/local?token=test-launch-token-123", nil, nil); status != 401 || decodeErr(t, body).Error.Code != "unauthenticated" {
		t.Fatalf("replayed launch token status=%d body=%s", status, body)
	}
	cookie := hdr.Get("Set-Cookie")
	for _, want := range []string{"oa_session=", "HttpOnly", "SameSite=Strict", "Path=/"} {
		if !strings.Contains(cookie, want) {
			t.Errorf("local cookie missing %q: %q", want, cookie)
		}
	}
	if strings.Contains(cookie, "Secure") {
		t.Errorf("local cookie must not be Secure (plain http loopback): %q", cookie)
	}
	if !strings.HasPrefix(cookie, CookieName+"=") {
		t.Fatalf("session cookie missing: %q", cookie)
	}
	sessionCookie := strings.SplitN(strings.SplitN(cookie, ";", 2)[0], "=", 2)[1]
	if len(sessionCookie) < 32 {
		t.Fatalf("session cookie too short: %d", len(sessionCookie))
	}

	// The issued cookie authenticates API calls.
	status, _, body = e.do(t, nil, "GET", "/api/auth/session", nil, map[string]string{"Cookie": CookieName + "=" + sessionCookie})
	if status != 200 {
		t.Fatalf("session with cookie status=%d body=%s", status, body)
	}
	var sessResp map[string]any
	_ = json.Unmarshal(body, &sessResp)
	if sessResp["authenticated"] != true || sessResp["user"] != "local" || sessResp["role"] != "owner" || sessResp["mode"] != "local" || len(sessResp["csrf_token"].(string)) != 64 {
		t.Fatalf("session response=%v", sessResp)
	}

	// POST /api/auth/local equivalent (JSON body and header forms), each with a fresh one-time token.
	tok2, _ := e.srv.IssueLaunchToken()
	status, _, body = e.do(t, nil, "POST", "/api/auth/local", []byte(`{"token":"`+tok2+`"}`), nil)
	if status != 200 {
		t.Fatalf("auth/local API status=%d body=%s", status, body)
	}
	_ = json.Unmarshal(body, &sessResp)
	if sessResp["authenticated"] != true || sessResp["csrf_token"] == "" {
		t.Fatalf("auth/local API response=%v", sessResp)
	}
	// Replaying the consumed token via the API is rejected.
	if status, _, _ := e.do(t, nil, "POST", "/api/auth/local", []byte(`{"token":"`+tok2+`"}`), nil); status != 401 {
		t.Fatalf("replayed auth/local API token status=%d, want 401", status)
	}
	tok3, _ := e.srv.IssueLaunchToken()
	status, _, _ = e.do(t, nil, "POST", "/api/auth/local", nil, map[string]string{"X-Launch-Token": tok3})
	if status != 200 {
		t.Fatalf("auth/local API header token status=%d", status)
	}
	status, _, body = e.do(t, nil, "POST", "/api/auth/local", []byte(`{"token":"bad"}`), nil)
	if status != 401 || decodeErr(t, body).Error.Code != "unauthenticated" {
		t.Fatalf("auth/local API bad token status=%d", status)
	}
	// Server mode must hide local endpoints.
	se := newTestEnv(t, ModeServer, nil, nil)
	if status, _, _ := se.do(t, nil, "GET", "/auth/local?token=test-launch-token-123", nil, nil); status != 404 {
		t.Fatalf("server /auth/local status=%d, want 404", status)
	}
	if status, _, _ := se.do(t, nil, "POST", "/api/auth/local", []byte(`{"token":"x"}`), nil); status != 404 {
		t.Fatalf("server /api/auth/local status=%d, want 404", status)
	}
	// Reopen endpoint is local-only and requires the control token.
	if status, _, _ := se.do(t, nil, "POST", "/api/app/reopen", nil, nil); status != 404 {
		t.Fatalf("server reopen status=%d, want 404", status)
	}
	if status, _, _ := e.do(t, nil, "POST", "/api/app/reopen", nil, nil); status != 403 {
		t.Fatalf("local reopen without control token status=%d, want 403", status)
	}
	// Local mode has no password login endpoint.
	if status, _, _ := e.do(t, nil, "POST", "/api/auth/login", []byte(`{"username":"admin","password":"x"}`), nil); status != 404 {
		t.Fatalf("local /api/auth/login status=%d, want 404", status)
	}
}

func TestServerLoginCSRFAndLogout(t *testing.T) {
	e := newTestEnv(t, ModeServer, func(cfg *Config) { cfg.CookieSecure = false }, testRawRepos())
	jar, _ := cookiejar.New(nil)
	jarClient := &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	// Login endpoint method and validation.
	if status, hdr, _ := e.do(t, nil, "GET", "/api/auth/login", nil, nil); status != 405 || hdr.Get("Allow") != "POST" {
		t.Fatalf("GET login status=%d allow=%q", status, hdr.Get("Allow"))
	}
	if status, _, _ := e.do(t, jarClient, "POST", "/api/auth/login", []byte(`{"username":"admin"}`), nil); status != 401 {
		t.Fatalf("empty password status=%d, want 401", status)
	}
	if status, _, _ := e.do(t, jarClient, "POST", "/api/auth/login", []byte(`{"username":"admin","password":"x","extra":1}`), nil); status != 400 {
		t.Fatalf("unknown field login status=%d, want 400", status)
	}
	oversized := `{"username":"admin","password":"` + strings.Repeat("a", MaxBodyBytes+100) + `"}`
	if status, _, _ := e.do(t, jarClient, "POST", "/api/auth/login", []byte(oversized), nil); status != 413 {
		t.Fatalf("oversized login body status=%d, want 413", status)
	}
	if status, _, _ := e.do(t, jarClient, "POST", "/api/auth/login", []byte(`{"username":"`+strings.Repeat("a", 129)+`","password":"x"}`), nil); status != 400 {
		t.Fatalf("overlong username status=%d, want 400", status)
	}

	// Correct login.
	status, hdr, body := e.do(t, jarClient, "POST", "/api/auth/login", []byte(`{"username":"admin","password":"S3cure-Admin-Pass!"}`), nil)
	if status != 200 {
		t.Fatalf("login status=%d body=%s", status, body)
	}
	var lr map[string]any
	_ = json.Unmarshal(body, &lr)
	if lr["user"] != "admin" || lr["role"] != "admin" || lr["mode"] != "server" || lr["authenticated"] == false {
		t.Fatalf("login response=%v", lr)
	}
	csrf, _ := lr["csrf_token"].(string)
	if len(csrf) != 64 {
		t.Fatalf("csrf len=%d", len(csrf))
	}
	cookieHdr := ""
	for _, c := range hdr["Set-Cookie"] {
		if strings.HasPrefix(c, CookieName+"=") {
			cookieHdr = c
		}
	}
	for _, want := range []string{"HttpOnly", "SameSite=Strict", "Path=/"} {
		if !strings.Contains(cookieHdr, want) {
			t.Errorf("test server cookie missing %q: %q", want, cookieHdr)
		}
	}

	// Session endpoint through cookie jar.
	status, _, body = e.do(t, jarClient, "GET", "/api/auth/session", nil, nil)
	if status != 200 {
		t.Fatalf("session status=%d body=%s", status, body)
	}
	_ = json.Unmarshal(body, &lr)
	if lr["user"] != "admin" || lr["role"] != "admin" || lr["csrf_token"] != csrf {
		t.Fatalf("session response=%v", lr)
	}

	// Unsafe methods require CSRF header.
	status, _, body = e.do(t, jarClient, "PUT", "/api/repos/1/favorite", []byte(`{"favorite":true}`), nil)
	if status != 403 || decodeErr(t, body).Error.Code != "csrf_failed" {
		t.Fatalf("missing CSRF status=%d body=%s", status, body)
	}
	status, _, body = e.do(t, jarClient, "PUT", "/api/repos/1/favorite", []byte(`{"favorite":true}`), map[string]string{"X-CSRF-Token": "wrong"})
	if status != 403 || decodeErr(t, body).Error.Code != "csrf_failed" {
		t.Fatalf("wrong CSRF status=%d body=%s", status, body)
	}
	status, _, _ = e.do(t, jarClient, "PUT", "/api/repos/1/favorite", []byte(`{"favorite":true}`), map[string]string{"X-CSRF-Token": csrf})
	if status != 200 {
		t.Fatalf("valid CSRF status=%d body=%s", status, body)
	}
	// Server mode refuses remote shutdown even for authenticated admin.
	status, _, body = e.do(t, jarClient, "POST", "/api/app/shutdown", nil, map[string]string{"X-CSRF-Token": csrf})
	if status != 403 || decodeErr(t, body).Error.Code != "forbidden" {
		t.Fatalf("server shutdown status=%d body=%s", status, body)
	}
	// Logout without CSRF is rejected; with CSRF returns 204 and invalidates cookie.
	status, _, _ = e.do(t, jarClient, "POST", "/api/auth/logout", nil, nil)
	if status != 403 {
		t.Fatalf("logout without CSRF status=%d", status)
	}
	status, hdr, body = e.do(t, jarClient, "POST", "/api/auth/logout", nil, map[string]string{"X-CSRF-Token": csrf})
	if status != 204 || len(body) != 0 {
		t.Fatalf("logout status=%d body=%s", status, body)
	}
	if hdr.Get("Cache-Control") != "no-store" {
		t.Errorf("logout cache-control=%q", hdr.Get("Cache-Control"))
	}
	if status, _, _ := e.do(t, jarClient, "GET", "/api/auth/session", nil, nil); status != 401 {
		t.Fatalf("session after logout status=%d, want 401", status)
	}

	// Invalid session cookie.
	status, _, body = e.do(t, nil, "GET", "/api/repos", nil, map[string]string{"Cookie": CookieName + "=bogus"})
	if status != 401 || decodeErr(t, body).Error.Code != "unauthenticated" {
		t.Fatalf("bogus cookie status=%d", status)
	}
}

func TestServerLoginRateLimit(t *testing.T) {
	e := newTestEnv(t, ModeServer, func(cfg *Config) {
		cfg.CookieSecure = false
		cfg.TrustProxy = true
	}, nil)
	bad := []byte(`{"username":"admin","password":"Wrong-Password-123"}`)
	xff := "203.0.113.9"
	for i := 0; i < 5; i++ {
		status, _, body := e.do(t, nil, "POST", "/api/auth/login", bad, map[string]string{"X-Forwarded-For": "1.1.1.1, " + xff})
		if status != 401 || decodeErr(t, body).Error.Code != "invalid_credentials" {
			t.Fatalf("attempt %d status=%d body=%s", i+1, status, body)
		}
	}
	// 6th attempt is blocked even with the correct password.
	good := []byte(`{"username":"admin","password":"S3cure-Admin-Pass!"}`)
	status, hdr, body := e.do(t, nil, "POST", "/api/auth/login", good, map[string]string{"X-Forwarded-For": "1.1.1.1, " + xff})
	if status != 429 || decodeErr(t, body).Error.Code != "too_many_requests" {
		t.Fatalf("6th attempt status=%d body=%s", status, body)
	}
	if hdr.Get("Retry-After") == "" || hdr.Get("Retry-After") == "0" {
		t.Fatalf("Retry-After missing/invalid: %q", hdr.Get("Retry-After"))
	}
	// A different forwarded client IP is still allowed.
	status, _, body = e.do(t, nil, "POST", "/api/auth/login", good, map[string]string{"X-Forwarded-For": "203.0.113.10"})
	if status != 200 {
		t.Fatalf("other IP status=%d body=%s", status, body)
	}
	// Right-most XFF entry is used: prepending a spoofed address does not bypass the block.
	status, _, _ = e.do(t, nil, "POST", "/api/auth/login", good, map[string]string{"X-Forwarded-For": "198.51.100.77, " + xff})
	if status != 429 {
		t.Fatalf("spoofed left-most XFF bypassed limiter: status=%d", status)
	}
}

func TestListReposAPIValidationAndFavorites(t *testing.T) {
	e := newTestEnv(t, ModeLocal, nil, testRawRepos())
	sess := e.session(t, "local", "owner")
	h := authHdr(sess, false)
	hCSRF := authHdr(sess, true)

	status, hdr, body := e.do(t, nil, "GET", "/api/repos", nil, h)
	if status != 200 || hdr.Get("Cache-Control") != "no-store" {
		t.Fatalf("list status=%d cc=%q", status, hdr.Get("Cache-Control"))
	}
	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatal(err)
	}
	qObj, ok := raw["query"].(map[string]any)
	if !ok {
		t.Fatalf("query object missing: %v", raw)
	}
	if _, has := qObj["page"]; has {
		t.Errorf("query object must not expose page")
	}
	if _, has := qObj["page_size"]; has {
		t.Errorf("query object must not expose page_size")
	}
	if raw["total"].(float64) != 3 || len(raw["items"].([]any)) != 3 {
		t.Fatalf("unexpected list payload: total=%v", raw["total"])
	}
	if qObj["archived"] != "exclude" || qObj["sort"] != "relevance" {
		t.Errorf("query defaults wrong: %v", qObj)
	}

	// Filters via HTTP.
	status, _, body = e.do(t, nil, "GET", "/api/repos?q=%E6%9C%BA%E5%99%A8%E8%A7%86%E8%A7%89", nil, h)
	if status != 200 {
		t.Fatalf("search status=%d", status)
	}
	var lr model.RepoList
	_ = json.Unmarshal(body, &lr)
	if lr.Total != 1 || lr.Items[0].ID != 1 {
		t.Fatalf("search result total=%d", lr.Total)
	}
	status, _, body = e.do(t, nil, "GET", "/api/repos?category=infra&language=Go&min_stars=100&updated_days=30&archived=exclude&sort=stars&page=1&page_size=1", nil, h)
	if status != 200 {
		t.Fatalf("filtered status=%d body=%s", status, body)
	}
	_ = json.Unmarshal(body, &lr)
	if lr.Total != 1 || lr.Items[0].ID != 3 || lr.TotalPages != 1 {
		t.Fatalf("filtered result total=%d items=%+v", lr.Total, lr.Items)
	}
	// Favorites filter.
	status, _, body = e.do(t, nil, "GET", "/api/repos?favorite=1", nil, h)
	_ = json.Unmarshal(body, &lr)
	if status != 200 || lr.Total != 0 {
		t.Fatalf("favorites initially total=%d", lr.Total)
	}

	// Invalid query parameters -> 400 invalid_request.
	badQueries := []string{
		"page=0", "page=abc", "page=1000001", "page_size=0", "page_size=101", "page_size=x",
		"sort=bad", "category=nope", "resource_type=nope", "archived=maybe", "favorite=yes",
		"min_stars=-1", "min_stars=10000001", "min_stars=abc", "updated_days=5", "updated_days=366", "updated_days=x",
		"language=" + strings.Repeat("a", 61),
		"q=" + strings.Repeat("a", 201),
		"q=" + strings.Repeat("a", 65),
		"q=w1+w2+w3+w4+w5+w6+w7+w8+w9",
	}
	for _, q := range badQueries {
		status, _, body := e.do(t, nil, "GET", "/api/repos?"+q, nil, h)
		if status != 400 || decodeErr(t, body).Error.Code != "invalid_request" {
			t.Errorf("query %q: status=%d body=%s, want 400 invalid_request", q, status, body)
		}
	}
	// Boundary values are accepted.
	for _, q := range []string{"page_size=100", "page=1000000", "min_stars=10000000", "updated_days=365", "favorite=true", "favorite=0", "q=a+b+c+d+e+f+g+h", "q=" + strings.Repeat("a", 64)} {
		status, _, body := e.do(t, nil, "GET", "/api/repos?"+q, nil, h)
		if status != 200 {
			t.Errorf("valid query %q rejected: status=%d body=%s", q, status, body)
		}
	}

	// Single repo.
	status, _, body = e.do(t, nil, "GET", "/api/repos/2", nil, h)
	if status != 200 {
		t.Fatalf("get repo status=%d body=%s", status, body)
	}
	var repo model.Repo
	_ = json.Unmarshal(body, &repo)
	if repo.ID != 2 || repo.FullName != "acme/mcp-db" || repo.CategoryLabel == "" || repo.ResourceLabel == "" {
		t.Fatalf("repo payload=%+v", repo)
	}
	for path, want := range map[string]int{"/api/repos/999": 404, "/api/repos/abc": 400, "/api/repos/0": 400, "/api/repos/-1": 400, "/api/repos/2/unknown": 404} {
		status, _, body := e.do(t, nil, "GET", path, nil, h)
		if status != want {
			t.Errorf("GET %s status=%d want %d body=%s", path, status, want, body)
		}
	}

	// Favorite API.
	status, hdr, body = e.do(t, nil, "PUT", "/api/repos/2/favorite", []byte(`{"favorite":true}`), hCSRF)
	if status != 200 {
		t.Fatalf("favorite true status=%d body=%s", status, body)
	}
	var fav map[string]any
	_ = json.Unmarshal(body, &fav)
	if fav["id"].(float64) != 2 || fav["is_favorite"] != true || fav["favorite_at"] == "" {
		t.Fatalf("favorite response=%v", fav)
	}
	if hdr.Get("Content-Type") != "application/json; charset=utf-8" {
		t.Errorf("favorite content-type=%q", hdr.Get("Content-Type"))
	}
	status, _, body = e.do(t, nil, "PUT", "/api/repos/2/favorite", []byte(`{"favorite":false}`), hCSRF)
	_ = json.Unmarshal(body, &fav)
	if status != 200 || fav["is_favorite"] != false || fav["favorite_at"] != "" {
		t.Fatalf("unfavorite response=%v", fav)
	}
	if status, _, _ := e.do(t, nil, "PUT", "/api/repos/999/favorite", []byte(`{"favorite":true}`), hCSRF); status != 404 {
		t.Fatalf("favorite missing repo status=%d", status)
	}
	if status, _, body := e.do(t, nil, "PUT", "/api/repos/2/favorite", []byte(`{}`), hCSRF); status != 400 {
		t.Fatalf("missing favorite field status=%d body=%s", status, body)
	}
	if status, _, _ := e.do(t, nil, "PUT", "/api/repos/2/favorite", []byte(`{"favorite":true,"x":1}`), hCSRF); status != 400 {
		t.Fatalf("unknown favorite field status=%d", status)
	}
	if status, _, _ := e.do(t, nil, "PUT", "/api/repos/2/favorite", []byte(`{"favorite":true} trailing`), hCSRF); status != 400 {
		t.Fatalf("trailing JSON status=%d", status)
	}
	if status, hdr, _ := e.do(t, nil, "GET", "/api/repos/2/favorite", nil, h); status != 405 || hdr.Get("Allow") != "PUT" {
		t.Fatalf("GET favorite status=%d allow=%q", status, hdr.Get("Allow"))
	}
	if status, _, _ := e.do(t, nil, "PUT", "/api/repos/2/favorite", bytes.Repeat([]byte(" "), MaxBodyBytes+1), hCSRF); status != 413 {
		t.Fatalf("oversized favorite body status=%d", status)
	}
	// Missing CSRF on unsafe method.
	if status, _, body := e.do(t, nil, "PUT", "/api/repos/2/favorite", []byte(`{"favorite":true}`), h); status != 403 || decodeErr(t, body).Error.Code != "csrf_failed" {
		t.Fatalf("favorite without CSRF status=%d body=%s", status, body)
	}
}

func TestMetaSyncShutdownFlow(t *testing.T) {
	var mu sync.Mutex
	release := make(chan struct{})
	requestSeen := make(chan struct{}, 1)
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		select {
		case requestSeen <- struct{}{}:
		default:
		}
		mu.Unlock()
		<-release
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"total_count":1,"incomplete_results":false,"items":[{"id":77,"full_name":"acme/new-repo","name":"new-repo","owner":{"login":"acme"},"description":"fresh repo","html_url":"https://github.com/acme/new-repo","language":"Go","topics":["mcp"],"stargazers_count":42,"forks_count":1,"open_issues_count":0,"license":{"spdx_id":"MIT"},"archived":false,"fork":false,"pushed_at":"2026-12-23T00:00:00Z","updated_at":"2026-12-23T00:00:00Z","created_at":"2026-01-01T00:00:00Z"}]}`))
	}))
	defer gh.Close()

	backupDir := filepath.Join(t.TempDir(), "backups")
	client := github.NewClient("")
	client.BaseURL = gh.URL
	client.MinInterval = 0
	e := newTestEnv(t, ModeLocal, func(cfg *Config) {
		cfg.GitHubClient = client
		cfg.MaxRepos = 50000
		cfg.DBSoftLimit = 700 * 1024 * 1024
		cfg.CollectorOptions = collectorOptionsForTest("q-test", backupDir)
	}, nil)
	sess := e.session(t, "local", "owner")
	h := authHdr(sess, false)
	hCSRF := authHdr(sess, true)

	// Meta before sync.
	status, _, body := e.do(t, nil, "GET", "/api/meta", nil, h)
	if status != 200 {
		t.Fatalf("meta status=%d body=%s", status, body)
	}
	var meta model.Meta
	if err := json.Unmarshal(body, &meta); err != nil {
		t.Fatal(err)
	}
	if meta.Version != "1.0.0-rc2" || meta.Mode != "local" || meta.TotalRepos != 0 || meta.FavoriteCount != 0 || meta.DBBytes <= 0 || meta.DBSoftLimit != 700*1024*1024 || meta.MaxRepos != 50000 {
		t.Fatalf("meta fields wrong: %+v", meta)
	}
	if len(meta.Categories) != 19 || len(meta.ResourceTypes) != 6 || !meta.Features.LocalShutdown || !meta.Features.CanSync || meta.SyncRunning || meta.LastSync != nil || meta.LastSuccess != nil || meta.Storage.BudgetBytes != 1024*1024*1024 || meta.Storage.TotalBytes <= 0 {
		t.Fatalf("meta facets/features wrong: %+v", meta)
	}
	if meta.ServerTime != "2026-12-24T12:00:00Z" {
		t.Fatalf("server_time=%q", meta.ServerTime)
	}

	// Sync status initially empty.
	status, _, body = e.do(t, nil, "GET", "/api/sync/status", nil, h)
	if status != 200 {
		t.Fatalf("sync status=%d", status)
	}
	var st map[string]any
	_ = json.Unmarshal(body, &st)
	if st["running"] != false || st["run"] != nil || st["last_success"] != nil {
		t.Fatalf("initial sync status=%v", st)
	}

	// Start sync -> 202, then concurrent start -> 409.
	status, _, body = e.do(t, nil, "POST", "/api/sync", nil, hCSRF)
	if status != 202 {
		t.Fatalf("sync start status=%d body=%s", status, body)
	}
	var startResp map[string]any
	_ = json.Unmarshal(body, &startResp)
	if startResp["started"] != true || startResp["run_id"].(float64) <= 0 {
		t.Fatalf("sync start response=%v", startResp)
	}
	runID := int64(startResp["run_id"].(float64))
	select {
	case <-requestSeen:
	case <-time.After(2 * time.Second):
		t.Fatal("collector never called mock GitHub")
	}
	status, _, body = e.do(t, nil, "POST", "/api/sync", nil, hCSRF)
	if status != 409 || decodeErr(t, body).Error.Code != "sync_in_progress" {
		t.Fatalf("concurrent sync status=%d body=%s", status, body)
	}
	status, _, body = e.do(t, nil, "GET", "/api/sync/status", nil, h)
	_ = json.Unmarshal(body, &st)
	if st["running"] != true || st["run"] == nil {
		t.Fatalf("running sync status=%v", st)
	}
	runObj := st["run"].(map[string]any)
	if int64(runObj["id"].(float64)) != runID || runObj["status"] != "running" {
		t.Fatalf("running run payload=%v", runObj)
	}
	status, _, _ = e.do(t, nil, "GET", "/api/meta", nil, h)
	if status != 200 {
		t.Fatalf("meta during sync status=%d", status)
	}

	// Allow the sync to finish and wait for completion.
	close(release)
	deadline := time.Now().Add(5 * time.Second)
	for e.srv.syncIsRunning() {
		if time.Now().After(deadline) {
			t.Fatal("sync did not finish in time")
		}
		time.Sleep(10 * time.Millisecond)
	}
	status, _, body = e.do(t, nil, "GET", "/api/sync/status", nil, h)
	_ = json.Unmarshal(body, &st)
	if st["running"] != false || st["run"] == nil || st["last_success"] == nil {
		t.Fatalf("finished sync status=%v", st)
	}
	runObj = st["run"].(map[string]any)
	if runObj["status"] != "success" || int64(runObj["id"].(float64)) != runID {
		t.Fatalf("finished run=%v", runObj)
	}
	ls := st["last_success"].(map[string]any)
	if int64(ls["id"].(float64)) != runID {
		t.Fatalf("last_success=%v", ls)
	}
	// Meta reflects new data.
	status, _, body = e.do(t, nil, "GET", "/api/meta", nil, h)
	_ = json.Unmarshal(body, &meta)
	if meta.TotalRepos != 1 || meta.LastSync == nil || meta.LastSync.Status != "success" || meta.SyncRunning {
		t.Fatalf("meta after sync: total=%d last=%+v", meta.TotalRepos, meta.LastSync)
	}
	// Backup should have been produced by collector maintenance.
	entries, _ := os.ReadDir(backupDir)
	if len(entries) == 0 {
		t.Errorf("expected backup file in %s", backupDir)
	}

	// Local shutdown: 202 then Done fires.
	status, _, body = e.do(t, nil, "POST", "/api/app/shutdown", nil, hCSRF)
	if status != 202 {
		t.Fatalf("shutdown status=%d body=%s", status, body)
	}
	var sd map[string]any
	_ = json.Unmarshal(body, &sd)
	if sd["shutting_down"] != true {
		t.Fatalf("shutdown body=%v", sd)
	}
	select {
	case reason := <-e.srv.Done():
		if reason != "web" {
			t.Fatalf("shutdown reason=%q", reason)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Done() did not fire after shutdown")
	}
	// Second call is idempotent and does not panic/block.
	e.srv.RequestShutdown("again")
}

func TestEmbeddedWebBundleCompatibility(t *testing.T) {
	webFS, err := web.FS()
	if err != nil {
		t.Fatalf("web.FS: %v", err)
	}
	index, err := fs.ReadFile(webFS, "index.html")
	if err != nil {
		t.Fatalf("embedded index.html missing: %v", err)
	}
	html := string(index)
	if !strings.Contains(html, `<div id="app">`) {
		t.Errorf("index.html missing app mount")
	}
	scriptTags := regexp.MustCompile(`<script\b[^>]*>`).FindAllString(html, -1)
	if len(scriptTags) == 0 {
		t.Fatalf("index.html has no script tag")
	}
	for _, tag := range scriptTags {
		if !strings.Contains(tag, "src=") {
			t.Errorf("inline script would violate CSP script-src 'self': %s", tag)
		}
	}
	if strings.Contains(html, "http://") || strings.Contains(html, "https://") {
		t.Errorf("index.html references external origins (CSP default-src 'self' would block)")
	}
	refs := regexp.MustCompile(`(?:src|href)="(/assets/[^"]+)"`).FindAllStringSubmatch(html, -1)
	if len(refs) < 2 {
		t.Fatalf("expected built JS and CSS asset refs, got %d", len(refs))
	}
	for _, m := range refs {
		name := strings.TrimPrefix(m[1], "/")
		if _, err := fs.Stat(webFS, name); err != nil {
			t.Errorf("referenced asset %s missing from embedded dist: %v", name, err)
		}
	}

	e := newTestEnv(t, ModeLocal, func(cfg *Config) { cfg.WebFS = webFS }, nil)
	status, hdr, body := e.do(t, nil, "GET", "/", nil, nil)
	if status != 200 || !strings.Contains(string(body), `<div id="app">`) || hdr.Get("Cache-Control") != "no-cache" {
		t.Fatalf("embedded index status=%d cc=%q", status, hdr.Get("Cache-Control"))
	}
	for _, m := range refs {
		status, hdr, _ := e.do(t, nil, "GET", m[1], nil, nil)
		if status != 200 {
			t.Errorf("embedded asset %s status=%d", m[1], status)
		}
		if strings.HasSuffix(m[1], ".js") && !strings.HasPrefix(hdr.Get("Content-Type"), "text/javascript") {
			t.Errorf("JS asset content-type=%q", hdr.Get("Content-Type"))
		}
		if hdr.Get("Cache-Control") != "public, max-age=31536000, immutable" {
			t.Errorf("asset %s cache-control=%q", m[1], hdr.Get("Cache-Control"))
		}
	}
}

func TestParseListQueryDefaultsAndWhitespace(t *testing.T) {
	req := httptest.NewRequest("GET", "/api/repos?q=+hello++world+&category=web&resource_type=mcp&language=Rust&favorite=true&archived=only&sort=pushed&page=2&page_size=50", nil)
	lq, err := parseListQuery(req)
	if err != nil {
		t.Fatal(err)
	}
	if lq.Q != "hello  world" || lq.Category != "web" || lq.ResourceType != "mcp" || lq.Language != "Rust" || !lq.Favorite || lq.Archived != "only" || lq.Sort != "pushed" || lq.Page != 2 || lq.PageSize != 50 {
		t.Fatalf("parsed=%+v", lq)
	}
	req = httptest.NewRequest("GET", "/api/repos", nil)
	lq, err = parseListQuery(req)
	if err != nil {
		t.Fatal(err)
	}
	if lq.Archived != "exclude" || lq.Sort != "relevance" || lq.Page != 1 || lq.PageSize != 24 || lq.Favorite {
		t.Fatalf("defaults=%+v", lq)
	}
}