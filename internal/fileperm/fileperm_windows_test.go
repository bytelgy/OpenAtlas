//go:build windows

package fileperm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func assertPrivateACL(t *testing.T, path string) {
	t.Helper()
	sddl, err := PrivateDACLString(path)
	if err != nil {
		t.Fatalf("PrivateDACLString(%s): %v", path, err)
	}
	if !strings.Contains(sddl, "D:P") {
		t.Fatalf("%s: DACL is not protected (inheritance still enabled): %s", path, sddl)
	}
	// Broad built-in groups must not retain access.
	for _, bad := range []string{";;;WD)", ";;;BU)", ";;;AU)", ";;;BG)", ";;;AN)", ";;;DU)"} {
		if strings.Contains(sddl, bad) {
			t.Fatalf("%s: broad principal %s still present in DACL: %s", path, bad, sddl)
		}
	}
	sid, err := currentUserSID()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sddl, sid) {
		t.Fatalf("%s: current user SID %s missing from DACL: %s", path, sid, sddl)
	}
	for _, want := range []string{";;;SY)", ";;;BA)", sid} {
		if !strings.Contains(sddl, want) {
			t.Fatalf("%s: required principal %s missing from DACL: %s", path, want, sddl)
		}
	}
	// And no unexpected other allow ACEs: count occurrences of "(A;".
	if got := strings.Count(sddl, "(A;"); got != 3 {
		t.Fatalf("%s: expected exactly 3 allow ACEs (SY, BA, current user), got %d: %s", path, got, sddl)
	}
}

func TestSecureDirAndFileWindowsDACL(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "data")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := SecureDir(dir); err != nil {
		t.Fatalf("SecureDir: %v", err)
	}
	assertPrivateACL(t, dir)

	file := filepath.Join(dir, "auth.json")
	if err := os.WriteFile(file, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SecureFile(file); err != nil {
		t.Fatalf("SecureFile: %v", err)
	}
	assertPrivateACL(t, file)

	// A child created after securing the directory inherits only the three
	// private principals (no BU/WD/AU from parent inheritance).
	child := filepath.Join(dir, "child.txt")
	if err := os.WriteFile(child, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	sddl, err := PrivateDACLString(child)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{";;;WD)", ";;;BU)", ";;;AU)"} {
		if strings.Contains(sddl, bad) {
			t.Fatalf("child inherited broad principal %s: %s", bad, sddl)
		}
	}
}

func TestPrivateDACLStringErrors(t *testing.T) {
	if _, err := PrivateDACLString(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("expected error for missing path")
	}
}