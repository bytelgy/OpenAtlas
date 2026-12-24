//go:build !windows

package tray

import "errors"

var ErrUnsupported = errors.New("system tray is only available in the Windows build")

type Options struct {
	Title     string
	Tooltip   string
	OpenLabel string
	QuitLabel string
	Icon      []byte
	OnOpen    func()
	OnQuit    func()
}

// Run is a no-op on non-Windows platforms.
func Run(opts Options) error { return ErrUnsupported }

// Stop is a no-op on non-Windows platforms.
func Stop() {}