// Package fileperm tightens filesystem permissions for OpenAtlas private files.
//
// On Linux/macOS it applies 0700 (directories) and 0600 (files). On Windows it
// replaces the DACL with a protected ACL granting full control only to the
// current user, SYSTEM and Administrators, so the default inherited Users /
// Everyone read access is removed.
package fileperm

import "os"

// SecureDir restricts a directory (and new children inheriting the ACL) to the
// current user.
func SecureDir(path string) error {
	return secureDir(path)
}

// SecureFile restricts a single file to the current user.
func SecureFile(path string) error {
	return secureFile(path)
}

// ModeDir and ModeFile are the POSIX modes used on non-Windows platforms.
const (
	ModeDir  os.FileMode = 0o700
	ModeFile os.FileMode = 0o600
)