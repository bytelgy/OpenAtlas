package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime"
	"net"
	"net/http"
	"net/url"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"openatlas/internal/classifier"
	"openatlas/internal/collector"
	"openatlas/internal/database"
	"openatlas/internal/github"
	"openatlas/internal/model"
)

const (
	ModeLocal  = "local"
	ModeServer = "server"
	CookieName = "oa_session"
	MaxBodyBytes = 64 << 10
)

var ErrSyncInProgress = errors.New("sync already running")

// Config configures a Server. It is shared by local and server modes.
type Config struct {
	Mode         string
	Version      string
	WebFS        fs.FS // rooted at built web dist (index.html at root)
	Auth         *AuthConfig
	LocalToken   string
	// ControlToken authorises the local-only reopen endpoint that lets a second
	// launch of the desktop app ask the running instance for a fresh one-time
	// launch URL without exposing the launch token itself in runtime.json.
	ControlToken string
	// LaunchTokenTTL bounds the validity of an issued one-time launch token.
	LaunchTokenTTL time.Duration
	AllowedHosts []string
	CookieSecure bool
	TrustProxy   bool
	// TrustedProxyCIDRs restricts which direct peers may supply forwarded
	// headers when TrustProxy is enabled. Empty means loopback + private ranges.
	TrustedProxyCIDRs []string
	SessionTTL   time.Duration
	MaxRepos     int
	DBSoftLimit  int64
	TotalBudget  int64
	CollectorOptions collector.Options
	GitHubClient *github.Client
	SchedulerEnabled bool
	RefreshInterval  time.Duration
	Logger       *log.Logger
	Now          func() time.Time
}

type Server struct {
	cfg      Config
	store    *database.Store
	sessions *SessionManager
	limiter  *LoginLimiter
	logger   *log.Logger
	now      func() time.Time

	mu             sync.Mutex
	syncRunning    bool
	maintRunning   bool
	bgCtx          context.Context
	bgCancel       context.CancelFunc
	wg             sync.WaitGroup

	launchMu       sync.Mutex
	launchTokens   map[string]time.Time
	launchTokenTTL time.Duration
	controlToken   string
	trustedProxies []*net.IPNet
	// loginSem serialises Argon2id password checks so concurrent login attempts
	// cannot multiply the 64 MiB memory cost per request.
	loginSem chan struct{}

	shutdownCh   chan string
	shutdownOnce sync.Once
}

func New(cfg Config, store *database.Store) (*Server, error) {
	if store == nil {
		return nil, errors.New("server requires store")
	}
	if cfg.Mode == "" {
		cfg.Mode = ModeLocal
	}
	if cfg.Mode != ModeLocal && cfg.Mode != ModeServer {
		return nil, fmt.Errorf("unknown mode %q", cfg.Mode)
	}
	if cfg.Version == "" {
		cfg.Version = "1.0.0-rc2"
	}
	if cfg.SessionTTL <= 0 {
		cfg.SessionTTL = 24 * time.Hour
	}
	if cfg.RefreshInterval <= 0 {
		cfg.RefreshInterval = 12 * time.Hour
	}
	if cfg.MaxRepos <= 0 {
		cfg.MaxRepos = database.DefaultMaxRepos
	}
	if cfg.DBSoftLimit <= 0 {
		cfg.DBSoftLimit = 700 * 1024 * 1024
	}
	if cfg.TotalBudget <= 0 {
		cfg.TotalBudget = database.DefaultTotalBudgetBytes
	}
	if cfg.LaunchTokenTTL <= 0 {
		cfg.LaunchTokenTTL = 10 * time.Minute
	}
	if cfg.Mode == ModeLocal && strings.TrimSpace(cfg.LocalToken) == "" {
		return nil, errors.New("local mode requires a launch token")
	}
	if cfg.Mode == ModeServer {
		if cfg.Auth == nil {
			return nil, ErrAuthNotConfigured
		}
	}
	logger := cfg.Logger
	if logger == nil {
		logger = log.Default()
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Server{
		cfg: cfg, store: store, sessions: NewSessionManager(cfg.SessionTTL),
		limiter: NewLoginLimiter(5, 5*time.Minute, 5*time.Minute),
		logger: logger, now: nowFn,
		bgCtx: ctx, bgCancel: cancel,
		launchTokens: map[string]time.Time{}, launchTokenTTL: cfg.LaunchTokenTTL,
		controlToken: cfg.ControlToken,
		loginSem: make(chan struct{}, 1),
		shutdownCh: make(chan string, 1),
	}
	if cfg.Mode == ModeLocal {
		s.launchTokens[cfg.LocalToken] = nowFn().Add(cfg.LaunchTokenTTL)
	}
	for _, raw := range cfg.TrustedProxyCIDRs {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		if !strings.Contains(raw, "/") {
			if ip := net.ParseIP(raw); ip != nil {
				if ip.To4() != nil {
					raw += "/32"
				} else {
					raw += "/128"
				}
			}
		}
		_, ipnet, err := net.ParseCIDR(raw)
		if err != nil {
			logger.Printf("ignoring invalid trusted proxy CIDR %q: %v", raw, err)
			continue
		}
		s.trustedProxies = append(s.trustedProxies, ipnet)
	}
	return s, nil
}

// IssueLaunchToken creates a fresh single-use launch token (valid for
// LaunchTokenTTL) and returns it. Used by the local app shell to open the UI.
func (s *Server) IssueLaunchToken() (string, error) {
	tok, err := randomToken(32)
	if err != nil {
		return "", err
	}
	now := s.now()
	s.launchMu.Lock()
	for t, exp := range s.launchTokens {
		if !now.Before(exp) {
			delete(s.launchTokens, t)
		}
	}
	// Keep the live token map bounded; evict the soonest-expiring extra tokens.
	for len(s.launchTokens) >= 16 {
		var oldest string
		var oldestExp time.Time
		for t, exp := range s.launchTokens {
			if oldest == "" || exp.Before(oldestExp) {
				oldest, oldestExp = t, exp
			}
		}
		if oldest == "" {
			break
		}
		delete(s.launchTokens, oldest)
	}
	s.launchTokens[tok] = now.Add(s.launchTokenTTL)
	s.launchMu.Unlock()
	return tok, nil
}

// consumeLaunchToken validates and atomically invalidates a one-time token.
func (s *Server) consumeLaunchToken(raw string) bool {
	if raw == "" {
		return false
	}
	now := s.now()
	s.launchMu.Lock()
	defer s.launchMu.Unlock()
	for tok, exp := range s.launchTokens {
		if !now.Before(exp) {
			delete(s.launchTokens, tok)
			continue
		}
		if constantTimeEqual(raw, tok) {
			delete(s.launchTokens, tok)
			return true
		}
	}
	return false
}

func (s *Server) Store() *database.Store { return s.store }
func (s *Server) Sessions() *SessionManager { return s.sessions }
func (s *Server) Limiter() *LoginLimiter { return s.limiter }

// Done delivers the first shutdown reason (local web shutdown) and is then closed.
func (s *Server) Done() <-chan string { return s.shutdownCh }

// RequestShutdown signals the app shell to exit gracefully (safe to call multiple times).
func (s *Server) RequestShutdown(reason string) {
	s.shutdownOnce.Do(func() {
		s.shutdownCh <- reason
		close(s.shutdownCh)
	})
}

// Close cancels background work and waits for in-flight sync goroutine to exit.
func (s *Server) Close() {
	s.bgCancel()
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		s.logger.Printf("warning: background tasks did not exit within 15s")
	}
}

// StartScheduler launches the periodic sync scheduler on the background context.
func (s *Server) StartScheduler() {
	if !s.cfg.SchedulerEnabled {
		return
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		timer := time.NewTimer(5 * time.Second)
		defer timer.Stop()
		select {
		case <-s.bgCtx.Done():
			return
		case <-timer.C:
			s.schedulerTick()
		}
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-s.bgCtx.Done():
				return
			case <-ticker.C:
				s.schedulerTick()
			}
		}
	}()
}

func parseRFC3339(s string) (time.Time, bool) {
	if s == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

func (s *Server) schedulerTick() {
	if s.bgCtx.Err() != nil {
		return
	}
	s.mu.Lock()
	running := s.syncRunning || s.maintRunning
	s.mu.Unlock()
	if running {
		return
	}
	if blocked, _, _ := s.store.StorageBlocked(); blocked {
		return
	}
	now := s.now().UTC()
	last, err := s.store.LastSyncRun()
	if err != nil {
		s.logger.Printf("scheduler: read last sync: %v", err)
		return
	}
	due := false
	if last == nil {
		due = true
	} else {
		switch last.Status {
		case "success":
			if t, ok := parseRFC3339(last.StartedAt); ok {
				due = now.Sub(t) >= s.cfg.RefreshInterval
			} else {
				due = true
			}
		case "failed", "partial":
			if t, ok := parseRFC3339(last.NextRetryAt); ok {
				due = !now.Before(t)
			} else if t, ok := parseRFC3339(last.FinishedAt); ok {
				due = now.Sub(t) >= 30*time.Minute
			} else {
				due = true
			}
		default:
			// A stale "running" row without an active goroutine (e.g. crash) is retried.
			due = true
		}
	}
	if !due {
		return
	}
	if _, err := s.StartSync("scheduled"); err != nil {
		if !errors.Is(err, ErrSyncInProgress) {
			s.logger.Printf("scheduler: start sync: %v", err)
		}
	}
}

// StartSync launches an asynchronous collector run and returns its sync_runs id.
func (s *Server) StartSync(trigger string) (int64, error) {
	if blocked, _, _ := s.store.StorageBlocked(); blocked {
		return 0, database.ErrStorageBlocked
	}
	s.mu.Lock()
	if s.syncRunning || s.maintRunning {
		s.mu.Unlock()
		return 0, ErrSyncInProgress
	}
	if s.bgCtx.Err() != nil {
		s.mu.Unlock()
		return 0, errors.New("server is closing")
	}
	s.syncRunning = true
	s.mu.Unlock()

	runIDCh := make(chan int64, 1)
	var once sync.Once
	opts := s.cfg.CollectorOptions
	userProgress := opts.OnProgress
	opts.OnProgress = func(p collector.Progress) {
		once.Do(func() {
			select {
			case runIDCh <- p.RunID:
			default:
			}
		})
		if userProgress != nil {
			userProgress(p)
		}
		if p.Message != "" {
			s.logger.Printf("sync run=%d %d/%d: %s", p.RunID, p.QueriesDone, p.QueriesTotal, p.Message)
		}
	}
	if opts.BackupDir == "" {
		opts.BackupDir = s.cfg.CollectorOptions.BackupDir
	}
	cl := &collector.Collector{Store: s.store, Client: s.cfg.GitHubClient, Opts: opts}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer func() {
			s.mu.Lock()
			s.syncRunning = false
			s.mu.Unlock()
		}()
		res, err := cl.Run(s.bgCtx, trigger)
		if err != nil {
			s.logger.Printf("sync run failed to complete: %v", err)
			return
		}
		if res != nil && res.Run != nil {
			m := res.Maintenance
			s.logger.Printf("sync run=%d done status=%s new=%d upserted=%d trimmed=%d soft_removed=%d backup=%v",
				res.Run.ID, res.Run.Status, res.Run.ReposNew, res.Run.ReposUpserted, m.ReposTrimmed, m.SoftLimitRemoved, m.BackupFile != "")
		}
	}()
	select {
	case id := <-runIDCh:
		return id, nil
	case <-time.After(3 * time.Second):
		return 0, nil
	case <-s.bgCtx.Done():
		return 0, errors.New("server is closing")
	}
}

func (s *Server) syncIsRunning() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.syncRunning
}

func (s *Server) maintenanceIsRunning() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.maintRunning
}

// RunMaintenance executes storage maintenance synchronously (prune, budget
// enforcement, backup, optimize) and returns the report. It refuses to run
// while a sync is active so the two cannot race on trimming or backups.
func (s *Server) RunMaintenance() (model.MaintenanceReport, error) {
	s.mu.Lock()
	if s.syncRunning || s.maintRunning {
		s.mu.Unlock()
		return model.MaintenanceReport{}, ErrSyncInProgress
	}
	if s.bgCtx.Err() != nil {
		s.mu.Unlock()
		return model.MaintenanceReport{}, errors.New("server is closing")
	}
	s.maintRunning = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.maintRunning = false
		s.mu.Unlock()
	}()

	opts := s.cfg.CollectorOptions
	dataDir := opts.DataDir
	if dataDir == "" {
		dataDir = filepath.Dir(s.store.Path())
	}
	backupDir := opts.BackupDir
	if backupDir == "" {
		backupDir = filepath.Join(dataDir, "backups")
	}
	report, err := s.store.Maintain(database.MaintainOptions{
		DataDir:         dataDir,
		MaxRepos:        s.cfg.MaxRepos,
		TotalBudget:     s.cfg.TotalBudget,
		DBSoftLimit:     s.cfg.DBSoftLimit,
		BackupDir:       backupDir,
		BackupKeep:      opts.BackupKeep,
		SyncKeep:        opts.SyncKeep,
		MinCategoryKeep: opts.MinCategoryKeep,
		RunBackup:       true,
		RunOptimize:     true,
	})
	if err != nil {
		return report, err
	}
	return report, nil
}

// ---------- HTTP plumbing ----------

type statusWriter struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
	bytes       int
}

func (w *statusWriter) WriteHeader(code int) {
	if w.wroteHeader {
		return
	}
	w.status = code
	w.wroteHeader = true
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	n, err := w.ResponseWriter.Write(b)
	w.bytes += n
	return n, err
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if v == nil {
		return
	}
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(true)
	_ = enc.Encode(v)
}

type apiErrorBody struct {
	Error apiErrorDetail `json:"error"`
}

type apiErrorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, apiErrorBody{Error: apiErrorDetail{Code: code, Message: message}})
}

func (s *Server) setSecurityHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	if s.cfg.Mode == ModeServer {
		h.Set("Strict-Transport-Security", "max-age=31536000")
	}
}

func hostOnly(h string) string {
	h = strings.TrimSpace(strings.ToLower(h))
	if h == "" {
		return ""
	}
	if strings.HasPrefix(h, "[") {
		if host, _, err := net.SplitHostPort(h); err == nil {
			return strings.Trim(host, "[]")
		}
		return strings.Trim(h, "[]")
	}
	if host, _, err := net.SplitHostPort(h); err == nil {
		return host
	}
	return strings.TrimSuffix(h, ".")
}

func (s *Server) hostAllowed(rawHost string) bool {
	host := hostOnly(rawHost)
	if host == "" {
		return false
	}
	if s.cfg.Mode == ModeLocal {
		return host == "127.0.0.1" || host == "localhost"
	}
	isLoopback := host == "localhost" || host == "127.0.0.1" || host == "::1"
	// Loopback Host names stay allowed in server mode for in-host health checks.
	if isLoopback {
		return true
	}
	matchedConfigured := false
	for _, pat := range s.cfg.AllowedHosts {
		p := hostOnly(pat)
		if p == "" {
			continue
		}
		if host == p {
			matchedConfigured = true
			break
		}
		if strings.HasPrefix(p, "*.") {
			suffix := p[1:] // ".example.com"
			if strings.HasSuffix(host, suffix) && len(host) > len(suffix) {
				matchedConfigured = true
				break
			}
		}
	}
	if len(s.cfg.AllowedHosts) > 0 {
		// With an explicit host allowlist, IP literals are only accepted when
		// listed in it; otherwise the Host header could bypass the whitelist.
		return matchedConfigured
	}
	// No allowlist configured: direct-IP deployment is permitted.
	return net.ParseIP(host) != nil
}

// clientPeerIP returns the direct TCP peer address.
func clientPeerIP(r *http.Request) net.IP {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	return net.ParseIP(strings.Trim(host, "[]"))
}

// proxyTrusted reports whether forwarded headers may be trusted for this
// request. Only when TrustProxy is enabled in server mode and the direct peer
// is loopback, private, or in an explicitly configured trusted proxy CIDR.
func (s *Server) proxyTrusted(r *http.Request) bool {
	if s.cfg.Mode != ModeServer || !s.cfg.TrustProxy {
		return false
	}
	ip := clientPeerIP(r)
	if ip == nil {
		return false
	}
	for _, n := range s.trustedProxies {
		if n.Contains(ip) {
			return true
		}
	}
	return ip.IsLoopback() || ip.IsPrivate()
}

func isUnsafeMethod(m string) bool {
	switch m {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	return true
}

func (s *Server) sameOrigin(r *http.Request) bool {
	if strings.EqualFold(r.Header.Get("Sec-Fetch-Site"), "cross-site") {
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" || u.Scheme == "" {
		return false
	}
	proto := "http"
	if r.TLS != nil {
		proto = "https"
	} else if s.proxyTrusted(r) {
		xfp := r.Header.Get("X-Forwarded-Proto")
		if i := strings.Index(xfp, ","); i >= 0 {
			xfp = xfp[:i]
		}
		if strings.EqualFold(strings.TrimSpace(xfp), "https") {
			proto = "https"
		}
	}
	return strings.EqualFold(u.Scheme, proto) && strings.EqualFold(u.Host, r.Host)
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
	defer func() {
		// Request log deliberately excludes query strings, headers, cookies and IPs.
		p := r.URL.Path
		if p == "" {
			p = "/"
		}
		if strings.HasPrefix(p, "/api/") || strings.HasPrefix(p, "/auth/") || sw.status >= 400 {
			s.logger.Printf("http method=%s path=%s status=%d dur=%s bytes=%d", r.Method, p, sw.status, time.Since(start).Round(time.Microsecond), sw.bytes)
		}
	}()
	defer func() {
		if rec := recover(); rec != nil {
			s.logger.Printf("panic recovered: %v", rec)
			if !sw.wroteHeader {
				writeError(sw, http.StatusInternalServerError, "internal_error", "服务器内部错误")
			}
		}
	}()

	s.setSecurityHeaders(sw)
	if isUnsafeMethod(r.Method) {
		// Cap request bodies for all mutating methods; handlers decode within this limit.
		r.Body = http.MaxBytesReader(sw, r.Body, MaxBodyBytes)
	}

	if !s.hostAllowed(r.Host) {
		writeError(sw, http.StatusForbidden, "forbidden_host", "请求的主机名不被允许")
		return
	}
	if isUnsafeMethod(r.Method) && !s.sameOrigin(r) {
		writeError(sw, http.StatusForbidden, "forbidden_origin", "跨站请求被拒绝")
		return
	}

	p := r.URL.Path
	switch {
	case p == "/api/health":
		if !requireMethod(sw, r, http.MethodGet) { return }
		s.handleHealth(sw, r)
	case p == "/auth/local":
		if !requireMethod(sw, r, http.MethodGet) { return }
		s.handleAuthLocal(sw, r)
	case p == "/api/auth/local":
		if !requireMethod(sw, r, http.MethodPost) { return }
		s.handleAuthLocalAPI(sw, r)
	case p == "/api/auth/login":
		if !requireMethod(sw, r, http.MethodPost) { return }
		s.handleLogin(sw, r)
	case p == "/api/auth/session":
		if !requireMethod(sw, r, http.MethodGet) { return }
		s.withAuth(sw, r, true, s.handleSession)
	case p == "/api/auth/logout":
		if !requireMethod(sw, r, http.MethodPost) { return }
		s.withAuth(sw, r, true, s.handleLogout)
	case p == "/api/repos":
		if !requireMethod(sw, r, http.MethodGet) { return }
		s.withAuth(sw, r, true, s.handleListRepos)
	case p == "/api/meta":
		if !requireMethod(sw, r, http.MethodGet) { return }
		s.withAuth(sw, r, true, s.handleMeta)
	case p == "/api/sync":
		if !requireMethod(sw, r, http.MethodPost) { return }
		s.withAuth(sw, r, true, s.handleSyncStart)
	case p == "/api/sync/status":
		if !requireMethod(sw, r, http.MethodGet) { return }
		s.withAuth(sw, r, true, s.handleSyncStatus)
	case p == "/api/maintenance":
		if !requireMethod(sw, r, http.MethodPost) { return }
		s.withAuth(sw, r, true, s.handleMaintenance)
	case p == "/api/app/reopen":
		if !requireMethod(sw, r, http.MethodPost) { return }
		s.handleReopen(sw, r)
	case p == "/api/app/shutdown":
		if !requireMethod(sw, r, http.MethodPost) { return }
		s.withAuth(sw, r, true, s.handleShutdown)
	case strings.HasPrefix(p, "/api/repos/"):
		s.routeRepo(sw, r)
	case p == "/api" || strings.HasPrefix(p, "/api/"):
		writeError(sw, http.StatusNotFound, "not_found", "接口不存在")
	case p == "/auth" || strings.HasPrefix(p, "/auth/"):
		writeError(sw, http.StatusNotFound, "not_found", "页面不存在")
	default:
		s.handleStatic(sw, r)
	}
}

func requireMethod(w http.ResponseWriter, r *http.Request, method string) bool {
	if r.Method != method {
		w.Header().Set("Allow", method)
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "请求方法不被允许")
		return false
	}
	return true
}

func (s *Server) withAuth(w http.ResponseWriter, r *http.Request, csrf bool, next func(http.ResponseWriter, *http.Request, *Session)) {
	cookie, err := r.Cookie(CookieName)
	if err != nil || cookie.Value == "" {
		writeError(w, http.StatusUnauthorized, "unauthenticated", "需要登录")
		return
	}
	sess, ok := s.sessions.Get(cookie.Value)
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthenticated", "会话已失效，请重新登录")
		return
	}
	if csrf && isUnsafeMethod(r.Method) {
		token := r.Header.Get("X-CSRF-Token")
		if token == "" || !constantTimeEqual(token, sess.CSRF) {
			writeError(w, http.StatusForbidden, "csrf_failed", "CSRF 校验失败")
			return
		}
	}
	next(w, r, sess)
}

func constantTimeEqual(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	var v byte
	for i := 0; i < len(a); i++ {
		v |= a[i] ^ b[i]
	}
	return v == 0
}

func (s *Server) setSessionCookie(w http.ResponseWriter, sess *Session) {
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    sess.ID,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.cfg.CookieSecure,
		SameSite: http.SameSiteStrictMode,
		Expires:  sess.ExpiresAt,
		MaxAge:   int(time.Until(sess.ExpiresAt).Seconds()),
	})
}

func (s *Server) clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   s.cfg.CookieSecure,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   -1,
		Expires:  time.Unix(0, 0),
	})
}

func decodeJSONBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	if r.Body == nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "请求体不能为空")
		return false
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "请求体超过 64 KiB 限制")
			return false
		}
		if errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, "invalid_request", "请求体不能为空")
			return false
		}
		writeError(w, http.StatusBadRequest, "invalid_request", "请求体不是有效的 JSON")
		return false
	}
	// Reject trailing data after the first JSON value.
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "请求体超过 64 KiB 限制")
			return false
		}
		writeError(w, http.StatusBadRequest, "invalid_request", "请求体包含多余内容")
		return false
	}
	return true
}

func (s *Server) clientIP(r *http.Request) string {
	if s.proxyTrusted(r) {
		xff := r.Header.Get("X-Forwarded-For")
		if xff != "" {
			parts := strings.Split(xff, ",")
			// Use the right-most entry: it is the address observed by the trusted reverse proxy.
			last := strings.TrimSpace(parts[len(parts)-1])
			if ip := net.ParseIP(last); ip != nil {
				return ip.String()
			}
		}
	}
	if ip := clientPeerIP(r); ip != nil {
		return ip.String()
	}
	return r.RemoteAddr
}

// ---------- auth handlers ----------

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "ok", "service": "openatlas", "version": s.cfg.Version, "time": s.now().UTC().Format(time.RFC3339),
	})
}

func (s *Server) handleAuthLocal(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Mode != ModeLocal {
		writeError(w, http.StatusNotFound, "not_found", "接口不存在")
		return
	}
	token := r.URL.Query().Get("token")
	if !s.consumeLaunchToken(token) {
		writeError(w, http.StatusUnauthorized, "unauthenticated", "无效的启动令牌")
		return
	}
	sess, err := s.sessions.Create("local", "owner")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "无法创建会话")
		return
	}
	s.setSessionCookie(w, sess)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	http.Redirect(w, r, "/", http.StatusFound)
}

func (s *Server) handleAuthLocalAPI(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Mode != ModeLocal {
		writeError(w, http.StatusNotFound, "not_found", "接口不存在")
		return
	}
	token := r.Header.Get("X-Launch-Token")
	if token == "" {
		var body struct {
			Token string `json:"token"`
		}
		if !decodeJSONBody(w, r, &body) {
			return
		}
		token = body.Token
	}
	if token == "" || !s.consumeLaunchToken(token) {
		writeError(w, http.StatusUnauthorized, "unauthenticated", "无效的启动令牌")
		return
	}
	sess, err := s.sessions.Create("local", "owner")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "无法创建会话")
		return
	}
	s.setSessionCookie(w, sess)
	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated": true, "user": "local", "role": "owner", "mode": ModeLocal,
		"csrf_token": sess.CSRF, "version": s.cfg.Version, "expires_at": sess.ExpiresAt.UTC().Format(time.RFC3339),
	})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Mode != ModeServer {
		writeError(w, http.StatusNotFound, "not_found", "接口不存在")
		return
	}
	ip := s.clientIP(r)
	if ok, retry := s.limiter.Allow(ip); !ok {
		secs := int(retry.Seconds() + 0.999)
		if secs < 1 {
			secs = 1
		}
		w.Header().Set("Retry-After", strconv.Itoa(secs))
		writeError(w, http.StatusTooManyRequests, "too_many_requests", "登录失败次数过多，请稍后再试")
		return
	}
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !decodeJSONBody(w, r, &body) {
		return
	}
	if len(body.Username) > 128 || len(body.Password) > 512 {
		writeError(w, http.StatusBadRequest, "invalid_request", "请求参数过长")
		return
	}
	// Serialise Argon2id verification (64 MiB per call) with a short bounded
	// wait so concurrent login requests cannot exhaust memory.
	select {
	case s.loginSem <- struct{}{}:
		defer func() { <-s.loginSem }()
	case <-r.Context().Done():
		return
	case <-time.After(3 * time.Second):
		w.Header().Set("Retry-After", "1")
		writeError(w, http.StatusTooManyRequests, "login_busy", "登录请求过多，请稍后再试")
		return
	}
	if !s.cfg.Auth.CheckCredentials(body.Username, body.Password) {
		s.limiter.RecordFailure(ip)
		writeError(w, http.StatusUnauthorized, "invalid_credentials", "用户名或密码错误")
		return
	}
	s.limiter.RecordSuccess(ip)
	sess, err := s.sessions.Create(s.cfg.Auth.Username, "admin")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "无法创建会话")
		return
	}
	s.setSessionCookie(w, sess)
	writeJSON(w, http.StatusOK, map[string]any{
		"user": sess.User, "role": sess.Role, "mode": ModeServer,
		"csrf_token": sess.CSRF, "expires_at": sess.ExpiresAt.UTC().Format(time.RFC3339),
	})
}

func (s *Server) prepareSession(w http.ResponseWriter, r *http.Request) (*Session, bool) {
	cookie, err := r.Cookie(CookieName)
	if err != nil || cookie.Value == "" {
		writeError(w, http.StatusUnauthorized, "unauthenticated", "需要登录")
		return nil, false
	}
	sess, ok := s.sessions.Get(cookie.Value)
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthenticated", "会话已失效，请重新登录")
		return nil, false
	}
	return sess, true
}

func (s *Server) handleSession(w http.ResponseWriter, r *http.Request, sess *Session) {
	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated": true, "user": sess.User, "role": sess.Role, "mode": s.cfg.Mode,
		"csrf_token": sess.CSRF, "version": s.cfg.Version, "expires_at": sess.ExpiresAt.UTC().Format(time.RFC3339),
	})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request, sess *Session) {
	s.sessions.Delete(sess.ID)
	s.clearSessionCookie(w)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

// ---------- repos handlers ----------

func parseIntParam(raw, name string, def, min, max int64) (int64, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return def, nil
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || v < min || v > max {
		return 0, fmt.Errorf("%s must be an integer between %d and %d", name, min, max)
	}
	return v, nil
}

func isValidCategory(v string) bool {
	return classifier.ValidCategory(v)
}

func isValidResourceType(v string) bool {
	return classifier.ValidResourceType(v)
}

func parseListQuery(r *http.Request) (model.ListQuery, error) {
	vals := r.URL.Query()
	q := strings.TrimSpace(vals.Get("q"))
	if len([]rune(q)) > 200 {
		return model.ListQuery{}, errors.New("q must be at most 200 characters")
	}
	words := strings.Fields(q)
	if len(words) > 8 {
		return model.ListQuery{}, errors.New("q must contain at most 8 words")
	}
	for _, w := range words {
		if len([]rune(w)) > 64 {
			return model.ListQuery{}, errors.New("each search word must be at most 64 characters")
		}
	}
	category := strings.TrimSpace(vals.Get("category"))
	if category != "" && !isValidCategory(category) {
		return model.ListQuery{}, errors.New("category is not supported")
	}
	resourceType := strings.TrimSpace(vals.Get("resource_type"))
	if resourceType != "" && !isValidResourceType(resourceType) {
		return model.ListQuery{}, errors.New("resource_type is not supported")
	}
	language := strings.TrimSpace(vals.Get("language"))
	if len([]rune(language)) > 60 {
		return model.ListQuery{}, errors.New("language must be at most 60 characters")
	}
	license := strings.TrimSpace(vals.Get("license"))
	if len([]rune(license)) > 64 {
		return model.ListQuery{}, errors.New("license must be at most 64 characters")
	}
	for _, r := range license {
		if r < 0x20 || r == 0x7f {
			return model.ListQuery{}, errors.New("license contains control characters")
		}
	}
	fork := strings.TrimSpace(vals.Get("fork"))
	if fork == "" {
		fork = "exclude"
	}
	switch fork {
	case "exclude", "include", "only":
	default:
		return model.ListQuery{}, errors.New("fork must be exclude, include or only")
	}
	minStars, err := parseIntParam(vals.Get("min_stars"), "min_stars", 0, 0, 10_000_000)
	if err != nil {
		return model.ListQuery{}, err
	}
	updatedDays64, err := parseIntParam(vals.Get("updated_days"), "updated_days", 0, 0, 365)
	if err != nil {
		return model.ListQuery{}, err
	}
	updatedDays := int(updatedDays64)
	switch updatedDays {
	case 0, 1, 7, 30, 90, 365:
	default:
		return model.ListQuery{}, errors.New("updated_days must be one of 0, 1, 7, 30, 90, 365")
	}
	archived := strings.TrimSpace(vals.Get("archived"))
	if archived == "" {
		archived = "exclude"
	}
	switch archived {
	case "exclude", "include", "only":
	default:
		return model.ListQuery{}, errors.New("archived must be exclude, include or only")
	}
	favoriteRaw := strings.TrimSpace(vals.Get("favorite"))
	favorite := false
	switch strings.ToLower(favoriteRaw) {
	case "", "0", "false":
	case "1", "true":
		favorite = true
	default:
		return model.ListQuery{}, errors.New("favorite must be 0 or 1")
	}
	sortBy := strings.TrimSpace(vals.Get("sort"))
	if sortBy == "" {
		sortBy = "relevance"
	}
	switch sortBy {
	case "relevance", "stars", "pushed", "name":
	default:
		return model.ListQuery{}, errors.New("sort must be relevance, stars, pushed or name")
	}
	page64, err := parseIntParam(vals.Get("page"), "page", 1, 1, 1_000_000)
	if err != nil {
		return model.ListQuery{}, err
	}
	pageSize64, err := parseIntParam(vals.Get("page_size"), "page_size", 24, 1, 100)
	if err != nil {
		return model.ListQuery{}, err
	}
	return model.ListQuery{
		Q: q, Category: category, ResourceType: resourceType, Language: language,
		License: license, Fork: fork,
		MinStars: minStars, UpdatedDays: updatedDays, Archived: archived, Favorite: favorite,
		Sort: sortBy, Page: int(page64), PageSize: int(pageSize64),
	}, nil
}

func (s *Server) handleListRepos(w http.ResponseWriter, r *http.Request, sess *Session) {
	lq, err := parseListQuery(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	res, err := s.store.ListRepos(lq)
	if err != nil {
		s.logger.Printf("list repos error: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "查询项目失败")
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) routeRepo(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/repos/")
	if rest == "" {
		writeError(w, http.StatusNotFound, "not_found", "接口不存在")
		return
	}
	parts := strings.Split(rest, "/")
	if len(parts) == 1 {
		if !requireMethod(w, r, http.MethodGet) {
			return
		}
		s.withAuth(w, r, true, func(w http.ResponseWriter, r *http.Request, sess *Session) {
			id, err := strconv.ParseInt(parts[0], 10, 64)
			if err != nil || id <= 0 {
				writeError(w, http.StatusBadRequest, "invalid_request", "项目 ID 必须是正整数")
				return
			}
			repo, err := s.store.GetRepo(id)
			if errors.Is(err, database.ErrNotFound) {
				writeError(w, http.StatusNotFound, "not_found", "项目不存在")
				return
			}
			if err != nil {
				s.logger.Printf("get repo error: %v", err)
				writeError(w, http.StatusInternalServerError, "internal_error", "查询项目失败")
				return
			}
			writeJSON(w, http.StatusOK, repo)
		})
		return
	}
	if len(parts) == 2 && parts[1] == "favorite" {
		if !requireMethod(w, r, http.MethodPut) {
			return
		}
		s.withAuth(w, r, true, func(w http.ResponseWriter, r *http.Request, sess *Session) {
			id, err := strconv.ParseInt(parts[0], 10, 64)
			if err != nil || id <= 0 {
				writeError(w, http.StatusBadRequest, "invalid_request", "项目 ID 必须是正整数")
				return
			}
			var body struct {
				Favorite *bool `json:"favorite"`
			}
			if !decodeJSONBody(w, r, &body) {
				return
			}
			if body.Favorite == nil {
				writeError(w, http.StatusBadRequest, "invalid_request", "favorite 字段必填")
				return
			}
			repo, err := s.store.SetFavorite(id, *body.Favorite)
			if errors.Is(err, database.ErrNotFound) {
				writeError(w, http.StatusNotFound, "not_found", "项目不存在")
				return
			}
			if errors.Is(err, database.ErrStorageBlocked) {
				_, reason, _ := s.store.StorageBlocked()
				if reason == "" {
					reason = "存储空间已超过预算上限，请先清理或手动维护"
				}
				writeError(w, http.StatusInsufficientStorage, "storage_blocked", reason)
				return
			}
			if err != nil {
				s.logger.Printf("set favorite error: %v", err)
				writeError(w, http.StatusInternalServerError, "internal_error", "更新收藏失败")
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"id": repo.ID, "is_favorite": repo.IsFavorite, "favorite_at": repo.FavoriteAt})
		})
		return
	}
	writeError(w, http.StatusNotFound, "not_found", "接口不存在")
}

// ---------- meta / sync / shutdown ----------

func (s *Server) handleMeta(w http.ResponseWriter, r *http.Request, sess *Session) {
	total, favs, err := s.store.CountRepos()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "读取元数据失败")
		return
	}
	cats, rts, langs, err := s.store.Facets()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "读取筛选项失败")
		return
	}
	licenses, err := s.store.LicenseFacets()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "读取许可证筛选项失败")
		return
	}
	last, err := s.store.LastSyncRun()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "读取同步状态失败")
		return
	}
	lastSuccess, err := s.store.LastSuccessSyncRun()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "读取同步状态失败")
		return
	}
	seedAt, err := s.store.SeedGeneratedAt()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "读取种子信息失败")
		return
	}
	dataDir := s.cfg.CollectorOptions.DataDir
	if dataDir == "" {
		dataDir = filepath.Dir(s.store.Path())
	}
	storage, err := s.store.StorageStatus(dataDir, s.cfg.MaxRepos, s.cfg.TotalBudget, s.cfg.DBSoftLimit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "读取存储状态失败")
		return
	}
	blocked, _, _ := s.store.StorageBlocked()
	meta := model.Meta{
		Version: s.cfg.Version, Mode: s.cfg.Mode, TotalRepos: total, FavoriteCount: favs,
		DBBytes: storage.DBBytes, DBSoftLimit: s.cfg.DBSoftLimit, MaxRepos: s.cfg.MaxRepos,
		Categories: cats, ResourceTypes: rts, Languages: langs, Licenses: licenses,
		LastSync: last, LastSuccess: lastSuccess, SeedGeneratedAt: seedAt,
		Storage: storage, MaintenanceRunning: s.maintenanceIsRunning(),
		SyncRunning: s.syncIsRunning(), ServerTime: s.now().UTC().Format(time.RFC3339),
		Features: model.MetaFeatures{LocalShutdown: s.cfg.Mode == ModeLocal, CanSync: !blocked},
	}
	writeJSON(w, http.StatusOK, meta)
}

func (s *Server) handleMaintenance(w http.ResponseWriter, r *http.Request, sess *Session) {
	report, err := s.RunMaintenance()
	if errors.Is(err, ErrSyncInProgress) {
		writeError(w, http.StatusConflict, "sync_in_progress", "同步任务正在运行，请稍后再执行维护")
		return
	}
	if err != nil {
		s.logger.Printf("maintenance error: %v", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "维护任务失败")
		return
	}
	writeJSON(w, http.StatusOK, report)
}

func (s *Server) handleSyncStart(w http.ResponseWriter, r *http.Request, sess *Session) {
	id, err := s.StartSync("manual")
	if errors.Is(err, database.ErrStorageBlocked) {
		_, reason, _ := s.store.StorageBlocked()
		if reason == "" {
			reason = "存储空间已超过预算上限，请先清理或手动维护"
		}
		writeError(w, http.StatusInsufficientStorage, "storage_blocked", reason)
		return
	}
	if errors.Is(err, ErrSyncInProgress) {
		writeError(w, http.StatusConflict, "sync_in_progress", "已有同步任务正在运行")
		return
	}
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "service_unavailable", "服务正在关闭，无法启动同步")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"started": true, "run_id": id, "message": "同步任务已启动"})
}

func (s *Server) handleSyncStatus(w http.ResponseWriter, r *http.Request, sess *Session) {
	run, err := s.store.LastSyncRun()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "读取同步状态失败")
		return
	}
	lastSuccess, err := s.store.LastSuccessSyncRun()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "读取同步状态失败")
		return
	}
	var runVal any
	if run != nil {
		runVal = run
	}
	var lsVal any
	if lastSuccess != nil {
		lsVal = lastSuccess
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"running": s.syncIsRunning(), "maintenance_running": s.maintenanceIsRunning(),
		"run": runVal, "last_success": lsVal,
	})
}

// handleReopen lets a second local launch of the desktop app ask the already
// running instance for a fresh one-time login URL. It requires the per-run
// control token (stored in runtime.json, separate from launch tokens).
func (s *Server) handleReopen(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Mode != ModeLocal {
		writeError(w, http.StatusNotFound, "not_found", "接口不存在")
		return
	}
	if s.controlToken == "" {
		writeError(w, http.StatusForbidden, "forbidden", "未配置控制令牌")
		return
	}
	provided := r.Header.Get("X-OpenAtlas-Control")
	if provided == "" || !constantTimeEqual(provided, s.controlToken) {
		writeError(w, http.StatusForbidden, "forbidden", "无效的控制令牌")
		return
	}
	tok, err := s.IssueLaunchToken()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal_error", "无法生成启动令牌")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"login_url": "/auth/local?token=" + url.QueryEscape(tok),
		"expires_in_seconds": int(s.launchTokenTTL.Seconds()),
	})
}

func (s *Server) handleShutdown(w http.ResponseWriter, r *http.Request, sess *Session) {
	if s.cfg.Mode != ModeLocal {
		writeError(w, http.StatusForbidden, "forbidden", "服务器模式不允许通过此接口退出")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"shutting_down": true})
	// Give the client ~200ms to receive the response before the app shell begins shutdown.
	go func() {
		time.Sleep(200 * time.Millisecond)
		s.RequestShutdown("web")
	}()
}

// ---------- static files & SPA ----------

var contentTypes = map[string]string{
	".html": "text/html; charset=utf-8",
	".js":   "text/javascript; charset=utf-8",
	".mjs":  "text/javascript; charset=utf-8",
	".css":  "text/css; charset=utf-8",
	".json": "application/json; charset=utf-8",
	".svg":  "image/svg+xml",
	".png":  "image/png",
	".ico":  "image/x-icon",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".webp": "image/webp",
	".woff2": "font/woff2",
	".woff": "font/woff",
	".map":  "application/json",
	".txt":  "text/plain; charset=utf-8",
	".webmanifest": "application/manifest+json",
}

func contentTypeFor(name string) string {
	ext := strings.ToLower(path.Ext(name))
	if ct, ok := contentTypes[ext]; ok {
		return ct
	}
	if ct := mime.TypeByExtension(ext); ct != "" {
		return ct
	}
	return "application/octet-stream"
}

func (s *Server) serveWebFile(w http.ResponseWriter, r *http.Request, name string, cacheControl string) bool {
	if s.cfg.WebFS == nil {
		return false
	}
	data, err := fs.ReadFile(s.cfg.WebFS, name)
	if err != nil {
		return false
	}
	h := w.Header()
	h.Set("Content-Type", contentTypeFor(name))
	h.Set("Cache-Control", cacheControl)
	h.Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
	return true
}

func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "请求方法不被允许")
		return
	}
	if s.cfg.WebFS == nil {
		writeError(w, http.StatusNotFound, "not_found", "前端资源未构建")
		return
	}
	clean := path.Clean("/" + r.URL.Path)
	name := strings.TrimPrefix(clean, "/")
	if name == "" || name == "." {
		name = "index.html"
	}
	if strings.HasPrefix(name, "assets/") {
		if s.serveWebFile(w, r, name, "public, max-age=31536000, immutable") {
			return
		}
		writeError(w, http.StatusNotFound, "not_found", "资源不存在")
		return
	}
	if name == "index.html" {
		if s.serveWebFile(w, r, "index.html", "no-cache") {
			return
		}
		writeError(w, http.StatusNotFound, "not_found", "前端资源未构建")
		return
	}
	// Try a real top-level static file (favicon.svg, manifest.webmanifest, ...).
	if info, err := fs.Stat(s.cfg.WebFS, name); err == nil && info != nil && !info.IsDir() {
		if s.serveWebFile(w, r, name, "public, max-age=86400") {
			return
		}
	}
	// SPA fallback for client-side routes.
	if s.serveWebFile(w, r, "index.html", "no-cache") {
		return
	}
	writeError(w, http.StatusNotFound, "not_found", "页面不存在")
}