//go:build !windows

package app

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
)

func listenLocalExclusive(addr string) (net.Listener, error) {
	return net.Listen("tcp", addr)
}

func openBrowserURL(u string) error {
	cmdName := "xdg-open"
	if runtime.GOOS == "darwin" {
		cmdName = "open"
	}
	return exec.Command(cmdName, u).Start()
}

func ShowFatal(title, message string) {
	fmt.Fprintf(os.Stderr, "OpenAtlas: %s: %s\n", title, message)
}

// acquireSingleInstance uses an advisory flock on <dataDir>/openatlas.lock (non-Windows local mode).
func acquireSingleInstance(dataDir string) (release func(), already bool, err error) {
	if err := os.MkdirAll(dataDir, 0o750); err != nil {
		return nil, false, err
	}
	path := filepath.Join(dataDir, "openatlas.lock")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, true, nil
		}
		return nil, false, err
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, false, nil
}