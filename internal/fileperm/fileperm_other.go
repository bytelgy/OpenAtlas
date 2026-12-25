//go:build !windows

package fileperm

import "os"

func secureDir(path string) error {
	return os.Chmod(path, ModeDir)
}

func secureFile(path string) error {
	return os.Chmod(path, ModeFile)
}