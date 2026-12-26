package app

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"openatlas/internal/collector"
	"openatlas/internal/database"
	"openatlas/internal/fileperm"
	"openatlas/internal/github"
	"openatlas/internal/logging"
	"openatlas/internal/model"
	"openatlas/internal/server"
	"openatlas/internal/tray"
	"openatlas/web"
)

const (
	Version                = "1.0.0-rc3"
	DefaultLocalPort       = 38124
	DefaultServerListen    = "127.0.0.1:8080"
	DefaultRefresh         = 12 * time.Hour
	DefaultDBSoftLimitMB   = 700
	DefaultTotalBudgetMB   = 1024
	DefaultMaxRepos        = database.DefaultMaxRepos
	MaxRefresh             = 168 * time.Hour
	MinRefresh             = time.Hour
	MinTotalBudgetMB       = 1
	MaxTotalBudgetMB       = 102400
	lockFileName           = ".openatlas.lock"
	runtimeFileName        = "runtime.json"
)

// RuntimeInfo is written to <dataDir>/runtime.json while local mode is running.
// It never contains the launch token (which is one-time and kept in memory only);
// it carries a control token used solely by the local reopen endpoint. The file is
// restricted to the current user via fileperm (POSIX 0600 / Windows private DACL)
// and is never logged.
type RuntimeInfo struct {
	PID          int    `json:"pid"`
	BaseURL      string `json:"base_url"`
	Addr         string `json:"addr"`
	Version      string `json:"version"`
	StartedAt    string `json:"started_at"`
	ControlToken string `json:"control_token"`
}

type LocalOptions struct {
	DataDir          string
	Port             int
	Version          string
	NoBrowser        bool
	DisableTray      bool
	DisableScheduler bool
	WebFS            fs.FS
	RefreshInterval  time.Duration
	GitHubToken      string
	// ExitAfter is a test hook: when >0 the app shuts down automatically after this duration.
	ExitAfter time.Duration
}

type ServerOptions struct {
	DataDir          string
	Listen           string
	Version          string
	AllowedHosts     []string
	WebFS            fs.FS
	DisableScheduler bool
	RefreshInterval  time.Duration
	GitHubToken      string
	TrustProxy       bool
	CookieSecure     *bool
	// ExitAfter is a test hook: when >0 the app shuts down automatically after this duration.
	ExitAfter time.Duration
}

func resolveVersion(v string) string {
	if strings.TrimSpace(v) == "" {
		return Version
	}
	return v
}

// DefaultDataDir returns the platform-appropriate writable data directory.
func DefaultDataDir(mode string) string {
	if env := strings.TrimSpace(os.Getenv("OPENATLAS_DATA_DIR")); env != "" {
		if abs, err := filepath.Abs(env); err == nil {
			return abs
		}
		return env
	}
	if mode == server.ModeLocal {
		base := os.Getenv("LOCALAPPDATA")
		if base == "" {
			if d, err := os.UserConfigDir(); err == nil {
				base = d
			}
		}
		if base == "" {
			base = "."
		}
		abs, err := filepath.Abs(filepath.Join(base, "OpenAtlas"))
		if err == nil {
			return abs
		}
		return filepath.Join(base, "OpenAtlas")
	}
	abs, err := filepath.Abs("data")
	if err != nil {
		return "data"
	}
	return abs
}

func resolveWebFS(override fs.FS) (fs.FS, error) {
	if override != nil {
		return override, nil
	}
	return web.FS()
}

func newFileLogger(dataDir string, alsoStdout bool) (*log.Logger, *logging.RotatingWriter, error) {
	logDir := filepath.Join(dataDir, "logs")
	if err := os.MkdirAll(logDir, 0o700); err != nil {
		return nil, nil, fmt.Errorf("create log dir: %w", err)
	}
	if err := fileperm.SecureDir(logDir); err != nil {
		return nil, nil, fmt.Errorf("secure log dir: %w", err)
	}
	logPath := filepath.Join(logDir, "openatlas.log")
	rw, err := logging.NewRotatingWriter(logPath, 5*1024*1024, 3)
	if err != nil {
		return nil, nil, fmt.Errorf("open log file: %w", err)
	}
	var out io.Writer = rw
	if alsoStdout {
		out = io.MultiWriter(rw, os.Stdout)
	}
	return log.New(out, "", log.LstdFlags|log.LUTC), rw, nil
}

func envDurationHours(name string, def time.Duration) time.Duration {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return def
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v < 1 || v > 168 {
		return def
	}
	return time.Duration(v) * time.Hour
}

func resolveRefresh(v time.Duration) time.Duration {
	if v <= 0 {
		v = envDurationHours("OPENATLAS_REFRESH_HOURS", DefaultRefresh)
	}
	if v < MinRefresh {
		v = MinRefresh
	}
	if v > MaxRefresh {
		v = MaxRefresh
	}
	return v
}

func envIntInRange(name string, def, min, max int) int {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return def
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v < min || v > max {
		return def
	}
	return v
}

// resolveStorageBudget resolves the total application data budget and the
// database soft limit from environment variables (with production defaults).
func resolveStorageBudget() (totalBytes, softLimitBytes int64) {
	totalMB := envIntInRange("OPENATLAS_TOTAL_BUDGET_MB", DefaultTotalBudgetMB, MinTotalBudgetMB, MaxTotalBudgetMB)
	defSoft := DefaultDBSoftLimitMB
	if defSoft > totalMB {
		defSoft = totalMB
	}
	softMB := envIntInRange("OPENATLAS_DB_SOFT_LIMIT_MB", defSoft, 1, totalMB)
	return int64(totalMB) * 1024 * 1024, int64(softMB) * 1024 * 1024
}

func resolveTrustedProxyCIDRs() []string {
	raw := strings.TrimSpace(os.Getenv("OPENATLAS_TRUSTED_PROXY_CIDRS"))
	if raw == "" {
		return nil
	}
	var out []string
	for _, p := range strings.Split(raw, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func resolveGitHubToken(explicit string) string {
	if strings.TrimSpace(explicit) != "" {
		return strings.TrimSpace(explicit)
	}
	if t := strings.TrimSpace(os.Getenv("GITHUB_TOKEN")); t != "" {
		return t
	}
	return strings.TrimSpace(os.Getenv("GH_TOKEN"))
}

func newLaunchToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// prepareDataDir creates the data directory and applies private permissions.
func prepareDataDir(dataDir string) error {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return fmt.Errorf("创建数据目录失败: %w", err)
	}
	if err := fileperm.SecureDir(dataDir); err != nil {
		return fmt.Errorf("加固数据目录权限失败: %w", err)
	}
	backupDir := filepath.Join(dataDir, "backups")
	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		return fmt.Errorf("创建备份目录失败: %w", err)
	}
	if err := fileperm.SecureDir(backupDir); err != nil {
		return fmt.Errorf("加固备份目录权限失败: %w", err)
	}
	return nil
}

// secureDBFiles tightens permissions on the SQLite main database and sidecar files.
func secureDBFiles(dbPath string) error {
	for _, p := range []string{dbPath, dbPath + "-wal", dbPath + "-shm"} {
		if _, err := os.Stat(p); err != nil {
			continue
		}
		if err := fileperm.SecureFile(p); err != nil {
			return err
		}
	}
	return nil
}

func writeRuntimeFile(path string, info RuntimeInfo) error {
	b, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	if err := fileperm.SecureFile(tmp); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := fileperm.SecureFile(path); err != nil {
		return err
	}
	return nil
}

func readRuntimeFile(path string) (*RuntimeInfo, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var info RuntimeInfo
	if err := json.Unmarshal(b, &info); err != nil {
		return nil, err
	}
	return &info, nil
}

func removeRuntimeIfOwned(path string, pid int) {
	info, err := readRuntimeFile(path)
	if err != nil {
		return
	}
	if info.PID == pid {
		_ = os.Remove(path)
	}
}

// reopenExistingInstance asks a running local instance for a fresh one-time
// login URL using the control token from runtime.json.
func reopenExistingInstance(info *RuntimeInfo) (string, error) {
	if info == nil || strings.TrimSpace(info.BaseURL) == "" || strings.TrimSpace(info.ControlToken) == "" {
		return "", errors.New("现有实例的运行信息不完整（可能是旧版本），请先退出旧实例后重试")
	}
	u, err := url.Parse(info.BaseURL)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.Port() == "" {
		return "", errors.New("现有实例地址异常")
	}
	client := &http.Client{Timeout: 3 * time.Second}
	req, err := http.NewRequest(http.MethodPost, strings.TrimRight(info.BaseURL, "/")+"/api/app/reopen", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("X-OpenAtlas-Control", info.ControlToken)
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("联系现有实例失败: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<10))
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("现有实例拒绝重新打开 (HTTP %d)", resp.StatusCode)
	}
	var out struct {
		LoginURL string `json:"login_url"`
	}
	if err := json.Unmarshal(body, &out); err != nil || !strings.HasPrefix(out.LoginURL, "/auth/local?token=") {
		return "", errors.New("现有实例返回了无效的登录地址")
	}
	return strings.TrimRight(info.BaseURL, "/") + out.LoginURL, nil
}

// RunLocal starts OpenAtlas in desktop/local mode: exclusive loopback listener, one-time
// launch tokens, browser auto-open, tray icon (Windows), graceful shutdown paths and scheduler.
func RunLocal(opts LocalOptions) (err error) {
	version := resolveVersion(opts.Version)
	dataDir := strings.TrimSpace(opts.DataDir)
	if dataDir == "" {
		dataDir = DefaultDataDir(server.ModeLocal)
	}
	if abs, e := filepath.Abs(dataDir); e == nil {
		dataDir = abs
	}
	if err := prepareDataDir(dataDir); err != nil {
		return err
	}
	logger, logWriter, err := newFileLogger(dataDir, false)
	if err != nil {
		return err
	}
	defer logWriter.Close()
	logger.Printf("openatlas local starting version=%s data_dir=%s", version, dataDir)

	release, already, err := acquireDataDirLock(dataDir)
	if err != nil {
		return fmt.Errorf("单实例检查失败: %w", err)
	}
	if already {
		// Another instance owns the data directory: ask it for a fresh one-time login URL.
		runtimePath := filepath.Join(dataDir, runtimeFileName)
		var info *RuntimeInfo
		for i := 0; i < 15; i++ {
			if got, rerr := readRuntimeFile(runtimePath); rerr == nil && got.BaseURL != "" {
				info = got
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		if info == nil {
			return errors.New("OpenAtlas 已在运行，但未能读取现有实例地址；请通过系统托盘或任务管理器退出后重试")
		}
		loginURL, rerr := reopenExistingInstance(info)
		if rerr != nil {
			return fmt.Errorf("OpenAtlas 已在运行: %w", rerr)
		}
		if !opts.NoBrowser {
			if berr := openBrowserURL(loginURL); berr != nil {
				logger.Printf("second instance: open browser failed: %v", berr)
			}
		}
		fmt.Println("OpenAtlas 已在运行，已尝试在浏览器中打开现有窗口。")
		return nil
	}
	defer release()

	totalBudget, softLimit := resolveStorageBudget()
	maxRepos := DefaultMaxRepos
	dbPath := filepath.Join(dataDir, "openatlas.db")
	backupDir := filepath.Join(dataDir, "backups")
	store, err := database.Open(dbPath, backupDir)
	if err != nil {
		return fmt.Errorf("打开数据库失败: %w", err)
	}
	defer store.Close()
	if err := secureDBFiles(dbPath); err != nil {
		return fmt.Errorf("加固数据库文件权限失败: %w", err)
	}

	if created, serr := BootstrapSeed(store); serr != nil {
		logger.Printf("bootstrap seed failed: %v", serr)
	} else if created > 0 {
		logger.Printf("bootstrap seed loaded: %d repositories", created)
	}
	if err := secureDBFiles(dbPath); err != nil {
		return fmt.Errorf("加固数据库文件权限失败: %w", err)
	}
	if n, e := store.MarkStaleSyncRuns(time.Now()); e == nil && n > 0 {
		logger.Printf("marked %d interrupted sync run(s) as failed", n)
	}
	if gerr := store.RefreshStorageGuard(dataDir, maxRepos, totalBudget); gerr != nil {
		logger.Printf("refresh storage guard failed: %v", gerr)
	} else if blocked, reason, _ := store.StorageBlocked(); blocked {
		logger.Printf("storage guard active at startup: %s", reason)
	}

	webFS, err := resolveWebFS(opts.WebFS)
	if err != nil {
		return fmt.Errorf("加载前端资源失败: %w", err)
	}
	token, err := newLaunchToken()
	if err != nil {
		return fmt.Errorf("生成启动令牌失败: %w", err)
	}
	controlToken, err := newLaunchToken()
	if err != nil {
		return fmt.Errorf("生成控制令牌失败: %w", err)
	}

	refresh := resolveRefresh(opts.RefreshInterval)
	ghToken := resolveGitHubToken(opts.GitHubToken)
	ghClient := github.NewClient(ghToken)
	colOpts := collector.DefaultOptions()
	colOpts.DataDir = dataDir
	colOpts.BackupDir = backupDir
	colOpts.Logger = logger
	colOpts.TotalBudget = totalBudget
	colOpts.DBSoftLimit = softLimit
	colOpts.MaxRepos = maxRepos

	srv, err := server.New(server.Config{
		Mode:             server.ModeLocal,
		Version:          version,
		WebFS:            webFS,
		LocalToken:       token,
		ControlToken:     controlToken,
		AllowedHosts:     []string{"127.0.0.1", "localhost"},
		CookieSecure:     false,
		SessionTTL:       24 * time.Hour,
		MaxRepos:         maxRepos,
		DBSoftLimit:      softLimit,
		TotalBudget:      totalBudget,
		CollectorOptions: colOpts,
		GitHubClient:     ghClient,
		SchedulerEnabled: !opts.DisableScheduler,
		RefreshInterval:  refresh,
		Logger:           logger,
	}, store)
	if err != nil {
		return fmt.Errorf("初始化服务失败: %w", err)
	}

	port := opts.Port
	if port == 0 {
		port = DefaultLocalPort
	}
	if port < 0 {
		// Negative port is an explicit request for an ephemeral loopback port (tests).
		port = 0
	}
	listener, err := listenLocalExclusive(fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil && port != 0 {
		// Preferred port busy (possibly by an unrelated app): fall back to an ephemeral loopback port.
		logger.Printf("preferred local port %d unavailable (%v); using ephemeral loopback port", port, err)
		listener, err = listenLocalExclusive("127.0.0.1:0")
	}
	if err != nil {
		return fmt.Errorf("无法监听本机回环端口: %w", err)
	}
	tcpAddr, ok := listener.Addr().(*net.TCPAddr)
	if !ok {
		listener.Close()
		return errors.New("监听地址类型异常")
	}
	baseURL := fmt.Sprintf("http://127.0.0.1:%d", tcpAddr.Port)
	launchURL := baseURL + "/auth/local?token=" + url.QueryEscape(token)

	refreshLoginURL := func() (string, error) {
		fresh, terr := srv.IssueLaunchToken()
		if terr != nil {
			return "", terr
		}
		return baseURL + "/auth/local?token=" + url.QueryEscape(fresh), nil
	}

	runtimePath := filepath.Join(dataDir, runtimeFileName)
	rt := RuntimeInfo{
		PID: os.Getpid(), BaseURL: baseURL, Addr: listener.Addr().String(),
		Version: version, StartedAt: time.Now().UTC().Format(time.RFC3339),
		ControlToken: controlToken,
	}
	if err := writeRuntimeFile(runtimePath, rt); err != nil {
		listener.Close()
		return fmt.Errorf("写入运行信息失败: %w", err)
	}
	defer removeRuntimeIfOwned(runtimePath, os.Getpid())

	httpSrv := &http.Server{
		Handler:           srv,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    64 << 10,
		ErrorLog:          logger,
	}
	serveCh := make(chan error, 1)
	go func() {
		e := httpSrv.Serve(listener)
		if errors.Is(e, http.ErrServerClosed) {
			e = nil
		}
		serveCh <- e
	}()
	srv.StartScheduler()
	logger.Printf("openatlas local listening addr=%s version=%s total_budget_bytes=%d db_soft_limit_bytes=%d (loopback only)",
		listener.Addr().String(), version, totalBudget, softLimit)

	if !opts.DisableTray {
		go func() {
			terr := tray.Run(tray.Options{
				Title: "OpenAtlas", Icon: tray.MakeIcon(32),
				OnOpen: func() {
					u, uerr := refreshLoginURL()
					if uerr != nil {
						logger.Printf("tray: issue launch token failed: %v", uerr)
						return
					}
					_ = openBrowserURL(u)
				},
				OnQuit: func() { srv.RequestShutdown("tray") },
			})
			if terr != nil {
				logger.Printf("tray unavailable: %v", terr)
			}
		}()
	}
	if !opts.NoBrowser {
		if berr := openBrowserURL(launchURL); berr != nil {
			logger.Printf("open browser failed: %v", berr)
		}
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	var exitTimer <-chan time.Time
	if opts.ExitAfter > 0 {
		t := time.NewTimer(opts.ExitAfter)
		defer t.Stop()
		exitTimer = t.C
	}

	var runErr error
	reason := ""
	select {
	case reason = <-srv.Done():
	case sig := <-sigCh:
		reason = "signal:" + sig.String()
	case e := <-serveCh:
		reason = "serve_error"
		runErr = e
	case <-exitTimer:
		reason = "exit_after_hook"
	}
	logger.Printf("openatlas local shutting down reason=%s", reason)
	tray.Stop()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutdownCtx)
	srv.Close()
	// Wait briefly for the Serve goroutine to finish (it returns ErrServerClosed -> nil).
	select {
	case <-serveCh:
	case <-time.After(2 * time.Second):
	}
	logger.Printf("openatlas local stopped")
	return runErr
}

// RunServer starts OpenAtlas in server mode: listening on the configured address, requiring
// auth.json (Argon2id), with reverse-proxy-aware host/origin/cookie handling.
func RunServer(opts ServerOptions) (err error) {
	version := resolveVersion(opts.Version)
	dataDir := strings.TrimSpace(opts.DataDir)
	if dataDir == "" {
		dataDir = DefaultDataDir(server.ModeServer)
	}
	if abs, e := filepath.Abs(dataDir); e == nil {
		dataDir = abs
	}
	if err := prepareDataDir(dataDir); err != nil {
		return err
	}
	logger, logWriter, err := newFileLogger(dataDir, true)
	if err != nil {
		return err
	}
	defer logWriter.Close()
	logger.Printf("openatlas server starting version=%s data_dir=%s", version, dataDir)

	release, already, err := acquireDataDirLock(dataDir)
	if err != nil {
		return fmt.Errorf("数据目录锁失败: %w", err)
	}
	if already {
		return fmt.Errorf("数据目录 %s 已被另一个 OpenAtlas 进程占用（local/serve/maint 不能同时使用同一数据目录）", dataDir)
	}
	defer release()

	authPath := filepath.Join(dataDir, "auth.json")
	authCfg, err := server.LoadAuthFile(authPath)
	if err != nil {
		if errors.Is(err, server.ErrAuthNotConfigured) {
			return fmt.Errorf("未找到 %s；请先运行: openatlas passwd --data-dir %q", authPath, dataDir)
		}
		return fmt.Errorf("加载 %s 失败: %w", authPath, err)
	}
	if err := fileperm.SecureFile(authPath); err != nil {
		return fmt.Errorf("加固 auth.json 权限失败: %w", err)
	}

	totalBudget, softLimit := resolveStorageBudget()
	maxRepos := DefaultMaxRepos
	dbPath := filepath.Join(dataDir, "openatlas.db")
	store, err := database.Open(dbPath, filepath.Join(dataDir, "backups"))
	if err != nil {
		return fmt.Errorf("打开数据库失败: %w", err)
	}
	defer store.Close()
	if err := secureDBFiles(dbPath); err != nil {
		return fmt.Errorf("加固数据库文件权限失败: %w", err)
	}
	if created, serr := BootstrapSeed(store); serr != nil {
		logger.Printf("bootstrap seed failed: %v", serr)
	} else if created > 0 {
		logger.Printf("bootstrap seed loaded: %d repositories", created)
	}
	if err := secureDBFiles(dbPath); err != nil {
		return fmt.Errorf("加固数据库文件权限失败: %w", err)
	}
	if n, e := store.MarkStaleSyncRuns(time.Now()); e == nil && n > 0 {
		logger.Printf("marked %d interrupted sync run(s) as failed", n)
	}
	if gerr := store.RefreshStorageGuard(dataDir, maxRepos, totalBudget); gerr != nil {
		logger.Printf("refresh storage guard failed: %v", gerr)
	} else if blocked, reason, _ := store.StorageBlocked(); blocked {
		logger.Printf("storage guard active at startup: %s", reason)
	}

	webFS, err := resolveWebFS(opts.WebFS)
	if err != nil {
		return fmt.Errorf("加载前端资源失败: %w", err)
	}
	allowed := opts.AllowedHosts
	if env := strings.TrimSpace(os.Getenv("OPENATLAS_ALLOWED_HOSTS")); env != "" {
		allowed = nil
		for _, p := range strings.Split(env, ",") {
			if p = strings.TrimSpace(p); p != "" {
				allowed = append(allowed, p)
			}
		}
	}
	cookieSecure := true
	if opts.CookieSecure != nil {
		cookieSecure = *opts.CookieSecure
	} else if v := strings.ToLower(strings.TrimSpace(os.Getenv("OPENATLAS_COOKIE_SECURE"))); v == "false" || v == "0" {
		cookieSecure = false
	}
	trustProxy := opts.TrustProxy
	if v := strings.ToLower(strings.TrimSpace(os.Getenv("OPENATLAS_TRUST_PROXY"))); v == "1" || v == "true" {
		trustProxy = true
	}
	trustedProxyCIDRs := resolveTrustedProxyCIDRs()
	listen := strings.TrimSpace(opts.Listen)
	if listen == "" {
		if env := strings.TrimSpace(os.Getenv("OPENATLAS_LISTEN")); env != "" {
			listen = env
		} else {
			listen = DefaultServerListen
		}
	}
	refresh := resolveRefresh(opts.RefreshInterval)
	ghClient := github.NewClient(resolveGitHubToken(opts.GitHubToken))
	colOpts := collector.DefaultOptions()
	colOpts.DataDir = dataDir
	colOpts.BackupDir = filepath.Join(dataDir, "backups")
	colOpts.Logger = logger
	colOpts.TotalBudget = totalBudget
	colOpts.DBSoftLimit = softLimit
	colOpts.MaxRepos = maxRepos

	srv, err := server.New(server.Config{
		Mode:              server.ModeServer,
		Version:           version,
		WebFS:             webFS,
		Auth:              authCfg,
		AllowedHosts:      allowed,
		CookieSecure:      cookieSecure,
		TrustProxy:        trustProxy,
		TrustedProxyCIDRs: trustedProxyCIDRs,
		SessionTTL:        24 * time.Hour,
		MaxRepos:          maxRepos,
		DBSoftLimit:       softLimit,
		TotalBudget:       totalBudget,
		CollectorOptions:  colOpts,
		GitHubClient:      ghClient,
		SchedulerEnabled:  !opts.DisableScheduler,
		RefreshInterval:   refresh,
		Logger:            logger,
	}, store)
	if err != nil {
		return fmt.Errorf("初始化服务失败: %w", err)
	}

	listener, err := net.Listen("tcp", listen)
	if err != nil {
		return fmt.Errorf("监听 %s 失败: %w", listen, err)
	}
	httpSrv := &http.Server{
		Handler:           srv,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    64 << 10,
		ErrorLog:          logger,
	}
	serveCh := make(chan error, 1)
	go func() {
		e := httpSrv.Serve(listener)
		if errors.Is(e, http.ErrServerClosed) {
			e = nil
		}
		serveCh <- e
	}()
	srv.StartScheduler()
	logger.Printf("openatlas server listening=%s allowed_hosts=%d cookie_secure=%v trust_proxy=%v total_budget_bytes=%d db_soft_limit_bytes=%d refresh=%s",
		listener.Addr().String(), len(allowed), cookieSecure, trustProxy, totalBudget, softLimit, refresh)

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)
	var exitTimer <-chan time.Time
	if opts.ExitAfter > 0 {
		t := time.NewTimer(opts.ExitAfter)
		defer t.Stop()
		exitTimer = t.C
	}
	var runErr error
	select {
	case sig := <-sigCh:
		logger.Printf("openatlas server shutting down signal=%s", sig.String())
	case e := <-serveCh:
		logger.Printf("openatlas server serve error: %v", e)
		runErr = e
	case <-srv.Done():
		logger.Printf("openatlas server shutting down by request")
	case <-exitTimer:
		logger.Printf("openatlas server shutting down by exit_after hook")
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutdownCtx)
	srv.Close()
	logger.Printf("openatlas server stopped")
	return runErr
}

// MaintOptions controls the offline maintenance command.
type MaintOptions struct {
	DataDir     string
	PruneSync   bool
	Trim        bool
	MaxRepos    int
	Vacuum      bool
	Backup      bool
	BackupKeep  int
	RebuildFTS  bool
	Integrity   bool
	Optimize    bool
	TotalBudget int64
}

// MaintResult extends the honest MaintenanceReport with catalog totals for CLI output.
type MaintResult struct {
	model.MaintenanceReport
	TotalRepos    int64 `json:"total_repos"`
	FavoriteCount int64 `json:"favorite_count"`
	FTSRebuilt    bool  `json:"fts_rebuilt"`
}

// RunMaintenance performs explicit offline maintenance under the same data
// directory lock, total budget, backup ordering and write-guard rules as the server.
func RunMaintenance(opts MaintOptions) (MaintResult, error) {
	var res MaintResult
	dataDir := strings.TrimSpace(opts.DataDir)
	if dataDir == "" {
		dataDir = DefaultDataDir(server.ModeServer)
	}
	if abs, err := filepath.Abs(dataDir); err == nil {
		dataDir = abs
	}
	if err := prepareDataDir(dataDir); err != nil {
		return res, err
	}
	dbPath := filepath.Join(dataDir, "openatlas.db")
	if _, err := os.Stat(dbPath); err != nil {
		return res, fmt.Errorf("数据库不存在: %s", dbPath)
	}
	release, already, err := acquireDataDirLock(dataDir)
	if err != nil {
		return res, fmt.Errorf("数据目录锁失败: %w", err)
	}
	if already {
		return res, fmt.Errorf("数据目录 %s 已被另一个 OpenAtlas 进程占用（local/serve/maint 不能同时使用同一数据目录）", dataDir)
	}
	defer release()

	store, err := database.Open(dbPath, filepath.Join(dataDir, "backups"))
	if err != nil {
		return res, err
	}
	defer store.Close()
	if err := secureDBFiles(dbPath); err != nil {
		return res, fmt.Errorf("加固数据库文件权限失败: %w", err)
	}
	if opts.RebuildFTS {
		if err := store.ResetFTS(); err != nil {
			return res, err
		}
		res.FTSRebuilt = true
	}
	totalBudget, softLimit := resolveStorageBudget()
	if opts.TotalBudget > 0 {
		totalBudget = opts.TotalBudget
	}
	maxRepos := opts.MaxRepos
	if maxRepos <= 0 {
		maxRepos = DefaultMaxRepos
	}
	rep, err := store.Maintain(database.MaintainOptions{
		DataDir:     dataDir,
		MaxRepos:    maxRepos,
		TotalBudget: totalBudget,
		DBSoftLimit: softLimit,
		BackupDir:   filepath.Join(dataDir, "backups"),
		BackupKeep:  opts.BackupKeep,
		RunBackup:    opts.Backup,
		RunOptimize:  opts.Optimize,
		RunIntegrity: opts.Integrity,
		ForceVacuum:  opts.Vacuum,
	})
	if err != nil {
		return res, err
	}
	res.MaintenanceReport = rep
	res.TotalRepos, res.FavoriteCount, _ = store.CountRepos()
	if err := secureDBFiles(dbPath); err != nil {
		return res, fmt.Errorf("加固数据库文件权限失败: %w", err)
	}
	return res, nil
}