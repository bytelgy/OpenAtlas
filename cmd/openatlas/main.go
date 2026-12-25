package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/term"

	"openatlas/internal/app"
	"openatlas/internal/server"
)

const usageText = `OpenAtlas — 免费开源的 GitHub 项目发现目录（个人自部署）

用法:
  OpenAtlas.exe [local] [选项]        启动 Windows 本地模式（默认，双击即可）
  OpenAtlas.exe serve [选项]          启动服务器模式（Linux/容器/Docker Compose）
  OpenAtlas.exe passwd [选项]         设置服务器模式管理员密码（写入 auth.json）
  OpenAtlas.exe maint [选项]          离线维护：清理、压缩、备份、校验
  OpenAtlas.exe version               显示版本

常用环境变量:
  OPENATLAS_DATA_DIR             数据目录（默认：本地 %LOCALAPPDATA%\OpenAtlas；服务器 ./data）
  OPENATLAS_LISTEN               服务器监听地址（默认 127.0.0.1:8080）
  OPENATLAS_ALLOWED_HOSTS        服务器允许的域名（逗号分隔，支持 *.example.com）
  OPENATLAS_TRUST_PROXY=1        位于 Caddy 等可信反向代理之后时启用
  OPENATLAS_TRUSTED_PROXY_CIDRS  可选，可信代理 CIDR（逗号分隔；默认仅回环与私网地址）
  OPENATLAS_COOKIE_SECURE=false  仅本机无 HTTPS 测试时允许（生产保持默认 true）
  OPENATLAS_REFRESH_HOURS        自动同步间隔小时（1-168，默认 12）
  OPENATLAS_TOTAL_BUDGET_MB      应用数据目录总预算（默认 1024，即 1 GiB）
  OPENATLAS_DB_SOFT_LIMIT_MB     数据库软上限（默认 700，不得超过总预算）
  GITHUB_TOKEN / GH_TOKEN        可选，提升 GitHub API 配额（不要写入公开文件）
`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "OpenAtlas:", err.Error())
		app.ShowFatal("OpenAtlas", err.Error())
		os.Exit(1)
	}
}

func run(args []string) error {
	// No arguments: local desktop mode (double-click experience).
	if len(args) == 0 {
		return runLocal(nil)
	}
	switch args[0] {
	case "local":
		return runLocal(args[1:])
	case "serve":
		return runServe(args[1:])
	case "passwd":
		return runPasswd(args[1:])
	case "maint":
		return runMaint(args[1:])
	case "version", "--version", "-v":
		fmt.Printf("OpenAtlas %s\n", app.Version)
		return nil
	case "help", "--help", "-h":
		fmt.Print(usageText)
		return nil
	}
	if strings.HasPrefix(args[0], "-") {
		return runLocal(args)
	}
	fmt.Print(usageText)
	return fmt.Errorf("未知命令: %s", args[0])
}

func webFSFromFlag(dir string) (fs.FS, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return nil, nil
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(filepath.Join(abs, "index.html")); err != nil {
		return nil, fmt.Errorf("--web-dir %s 中未找到 index.html: %w", abs, err)
	}
	return os.DirFS(abs), nil
}

func runLocal(args []string) error {
	fs := flag.NewFlagSet("local", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	dataDir := fs.String("data-dir", "", "数据目录")
	port := fs.Int("port", app.DefaultLocalPort, "本机回环端口（默认 38124，占用时自动换空闲端口）")
	noBrowser := fs.Bool("no-browser", false, "启动后不自动打开浏览器")
	noTray := fs.Bool("no-tray", false, "不启用系统托盘图标")
	noScheduler := fs.Bool("no-scheduler", false, "关闭后台定时同步")
	refreshHours := fs.Int("refresh-hours", 0, "自动同步间隔小时（1-168）")
	webDir := fs.String("web-dir", "", "开发用：使用外部前端构建目录替代内置界面")
	if err := fs.Parse(args); err != nil {
		return err
	}
	wfs, err := webFSFromFlag(*webDir)
	if err != nil {
		return err
	}
	var refresh time.Duration
	if *refreshHours > 0 {
		refresh = time.Duration(*refreshHours) * time.Hour
	}
	return app.RunLocal(app.LocalOptions{
		DataDir: *dataDir, Port: *port, NoBrowser: *noBrowser, DisableTray: *noTray,
		DisableScheduler: *noScheduler, WebFS: wfs, RefreshInterval: refresh,
	})
}

func runServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	dataDir := fs.String("data-dir", "", "数据目录")
	listen := fs.String("listen", "", "监听地址（默认 127.0.0.1:8080，可用 OPENATLAS_LISTEN 覆盖）")
	allowed := fs.String("allowed-hosts", "", "允许的 Host（逗号分隔，可用 OPENATLAS_ALLOWED_HOSTS 覆盖）")
	noScheduler := fs.Bool("no-scheduler", false, "关闭后台定时同步")
	refreshHours := fs.Int("refresh-hours", 0, "自动同步间隔小时（1-168）")
	webDir := fs.String("web-dir", "", "开发用：使用外部前端构建目录替代内置界面")
	if err := fs.Parse(args); err != nil {
		return err
	}
	wfs, err := webFSFromFlag(*webDir)
	if err != nil {
		return err
	}
	var hosts []string
	for _, p := range strings.Split(*allowed, ",") {
		if p = strings.TrimSpace(p); p != "" {
			hosts = append(hosts, p)
		}
	}
	var refresh time.Duration
	if *refreshHours > 0 {
		refresh = time.Duration(*refreshHours) * time.Hour
	}
	return app.RunServer(app.ServerOptions{
		DataDir: *dataDir, Listen: *listen, AllowedHosts: hosts, WebFS: wfs,
		DisableScheduler: *noScheduler, RefreshInterval: refresh,
	})
}

func runPasswd(args []string) error {
	fs := flag.NewFlagSet("passwd", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	dataDir := fs.String("data-dir", "", "数据目录")
	username := fs.String("username", "admin", "管理员用户名")
	if err := fs.Parse(args); err != nil {
		return err
	}
	dir := strings.TrimSpace(*dataDir)
	if dir == "" {
		dir = app.DefaultDataDir(server.ModeServer)
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	password := os.Getenv("OPENATLAS_PASSWORD")
	if password == "" {
		fd := int(os.Stdin.Fd())
		if !term.IsTerminal(fd) {
			return errors.New("非交互终端：请通过环境变量 OPENATLAS_PASSWORD 提供密码（避免出现在命令行历史中）")
		}
		fmt.Fprint(os.Stderr, "请输入管理员密码（至少 12 个字符，输入不回显）: ")
		b1, rerr := term.ReadPassword(fd)
		fmt.Fprintln(os.Stderr)
		if rerr != nil {
			return rerr
		}
		fmt.Fprint(os.Stderr, "请再次输入以确认: ")
		b2, rerr := term.ReadPassword(fd)
		fmt.Fprintln(os.Stderr)
		if rerr != nil {
			return rerr
		}
		if string(b1) != string(b2) {
			return errors.New("两次输入的密码不一致")
		}
		password = string(b1)
	}
	path := filepath.Join(abs, "auth.json")
	if err := server.WriteAuthFile(path, *username, password); err != nil {
		return err
	}
	fmt.Printf("已写入管理员凭据（Argon2id 哈希）: %s\n用户名: %s\n", path, strings.TrimSpace(*username))
	return nil
}

func runMaint(args []string) error {
	fs := flag.NewFlagSet("maint", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	dataDir := fs.String("data-dir", "", "数据目录")
	pruneSync := fs.Bool("prune-sync", false, "只保留最近 50 条同步记录")
	trim := fs.Bool("trim", true, "裁剪超出 max-repos 的非收藏项目（维护始终执行）")
	maxRepos := fs.Int("max-repos", 25000, "最大项目数")
	vacuum := fs.Bool("vacuum", false, "执行 VACUUM 压缩数据库（预算维护会自动按需压缩）")
	backup := fs.Bool("backup", false, "生成一致性备份并轮转")
	backupKeep := fs.Int("backup-keep", 3, "保留备份份数")
	rebuildFTS := fs.Bool("fts-rebuild", false, "重建 FTS5 搜索索引")
	integrity := fs.Bool("integrity", false, "执行 PRAGMA integrity_check")
	optimize := fs.Bool("optimize", false, "执行 PRAGMA optimize")
	if err := fs.Parse(args); err != nil {
		return err
	}
	res, err := app.RunMaintenance(app.MaintOptions{
		DataDir: *dataDir, PruneSync: *pruneSync, Trim: *trim, MaxRepos: *maxRepos,
		Vacuum: *vacuum, Backup: *backup, BackupKeep: *backupKeep, RebuildFTS: *rebuildFTS,
		Integrity: *integrity, Optimize: *optimize,
	})
	if err != nil {
		return err
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(res)
}