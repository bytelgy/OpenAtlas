//go:build windows

package app

import (
	"context"
	"errors"
	"net"
	"os/exec"
	"path/filepath"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"openatlas/internal/fileperm"
)

// listenLocalExclusive binds a local port with SO_EXCLUSIVEADDRUSE so another
// process cannot share or hijack the port. OpenAtlas never probes external health URLs.
func listenLocalExclusive(addr string) (net.Listener, error) {
	lc := net.ListenConfig{
		Control: func(network, address string, c syscall.RawConn) error {
			var sockErr error
			if err := c.Control(func(fd uintptr) {
				// SO_EXCLUSIVEADDRUSE = -5 (winsock2.h); not exported by x/sys/windows.
				sockErr = windows.SetsockoptInt(windows.Handle(fd), windows.SOL_SOCKET, -5, 1)
			}); err != nil {
				return err
			}
			return sockErr
		},
	}
	return lc.Listen(context.Background(), "tcp4", addr)
}

func openBrowserURL(u string) error {
	// rundll32 avoids flashing a console window from a GUI-subsystem binary.
	cmd := exec.Command("rundll32", "url.dll,FileProtocolHandler", u)
	return cmd.Start()
}

func ShowFatal(title, message string) {
	user32 := windows.NewLazySystemDLL("user32.dll")
	proc := user32.NewProc("MessageBoxW")
	t, _ := windows.UTF16PtrFromString(message)
	c, _ := windows.UTF16PtrFromString(title)
	const mbIconError = 0x00000010
	const mbOK = 0x00000000
	proc.Call(0, uintptr(unsafe.Pointer(t)), uintptr(unsafe.Pointer(c)), mbIconError|mbOK)
}

// acquireDataDirLock takes an exclusive, non-shared handle on
// <dataDir>/.openatlas.lock. Windows releases the handle automatically when the
// process exits, so a crash never leaves a stale lock. The same lock guards
// local, serve and maint modes for one data directory.
func acquireDataDirLock(dataDir string) (release func(), already bool, err error) {
	path := filepath.Join(dataDir, lockFileName)
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, false, err
	}
	h, err := windows.CreateFile(
		p,
		windows.GENERIC_READ|windows.GENERIC_WRITE,
		0, // no sharing: exclusive ownership
		nil,
		windows.OPEN_ALWAYS,
		windows.FILE_ATTRIBUTE_NORMAL,
		0,
	)
	if err != nil {
		if errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
			return nil, true, nil
		}
		return nil, false, err
	}
	_ = fileperm.SecureFile(path)
	return func() { _ = windows.CloseHandle(h) }, false, nil
}