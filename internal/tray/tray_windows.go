package tray

import (
	"errors"
	"sync"

	"github.com/getlantern/systray"
)

var ErrUnsupported = errors.New("system tray is not supported on this platform")

// Options configures the tray icon and actions.
type Options struct {
	Title     string
	Tooltip   string
	OpenLabel string
	QuitLabel string
	Icon      []byte
	OnOpen    func()
	OnQuit    func()
}

var (
	mu      sync.Mutex
	started bool
)

// Run blocks running the Windows notification-area message loop until Stop is called or Quit is selected.
func Run(opts Options) error {
	mu.Lock()
	if started {
		mu.Unlock()
		return errors.New("tray already running")
	}
	started = true
	mu.Unlock()
	defer func() {
		mu.Lock()
		started = false
		mu.Unlock()
	}()

	systray.Run(func() {
		if len(opts.Icon) > 0 {
			systray.SetIcon(opts.Icon)
		}
		title := opts.Title
		if title == "" {
			title = "OpenAtlas"
		}
		systray.SetTitle(title)
		tooltip := opts.Tooltip
		if tooltip == "" {
			tooltip = "OpenAtlas — 开源项目浏览器"
		}
		systray.SetTooltip(tooltip)
		openLabel := opts.OpenLabel
		if openLabel == "" {
			openLabel = "打开 OpenAtlas"
		}
		quitLabel := opts.QuitLabel
		if quitLabel == "" {
			quitLabel = "退出 OpenAtlas"
		}
		mOpen := systray.AddMenuItem(openLabel, "在浏览器中打开 OpenAtlas")
		mQuit := systray.AddMenuItem(quitLabel, "安全退出 OpenAtlas")
		go func() {
			for {
				select {
				case <-mOpen.ClickedCh:
					if opts.OnOpen != nil {
						opts.OnOpen()
					}
				case <-mQuit.ClickedCh:
					if opts.OnQuit != nil {
						opts.OnQuit()
					}
				}
			}
		}()
	}, func() {
		// onExit: nothing to clean up.
	})
	return nil
}

// Stop removes the tray icon and ends Run. Safe to call if the tray was never started.
func Stop() {
	mu.Lock()
	wasStarted := started
	mu.Unlock()
	if wasStarted {
		systray.Quit()
	}
}