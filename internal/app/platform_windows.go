//go:build windows

package app

import (
	"context"
	"errors"
	"net"
	"os/exec"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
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

// acquireSingleInstance creates a session-local named mutex. If another instance
// already owns it, already=true and the caller should reopen the existing URL.
func acquireSingleInstance(dataDir string) (release func(), already bool, err error) {
	name, err := windows.UTF16PtrFromString(`Local\OpenAtlas.SingleInstance`)
	if err != nil {
		return nil, false, err
	}
	handle, err := windows.CreateMutex(nil, false, name)
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		if handle != 0 {
			_ = windows.CloseHandle(handle)
		}
		return nil, true, nil
	}
	if err != nil {
		return nil, false, err
	}
	if handle == 0 {
		return nil, false, errors.New("CreateMutex returned null handle")
	}
	return func() { _ = windows.CloseHandle(handle) }, false, nil
}