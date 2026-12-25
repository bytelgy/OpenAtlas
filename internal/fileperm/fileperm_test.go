package fileperm

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestSecureDirAndFileNonWindowsModes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX mode assertions apply to non-Windows only")
	}
	dir := filepath.Join(t.TempDir(), "private")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := SecureDir(dir); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(dir)
	if err != nil || st.Mode().Perm() != ModeDir {
		t.Fatalf("dir mode=%v err=%v", st.Mode().Perm(), err)
	}
	file := filepath.Join(dir, "secret.json")
	if err := os.WriteFile(file, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := SecureFile(file); err != nil {
		t.Fatal(err)
	}
	st, err = os.Stat(file)
	if err != nil || st.Mode().Perm() != ModeFile {
		t.Fatalf("file mode=%v err=%v", st.Mode().Perm(), err)
	}
}