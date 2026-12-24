package logging

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(b)
}

func TestDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "logs", "openatlas.log")
	w, err := NewRotatingWriter(path, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if w.maxBytes != 5*1024*1024 || w.maxFiles != 3 {
		t.Fatalf("defaults maxBytes=%d maxFiles=%d", w.maxBytes, w.maxFiles)
	}
	defer w.Close()
	if _, err := w.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	if w.CurrentSize() != 5 || readFile(t, path) != "hello" {
		t.Fatalf("size=%d content=%q", w.CurrentSize(), readFile(t, path))
	}
	if w.CurrentFile() != path {
		t.Fatalf("CurrentFile=%q", w.CurrentFile())
	}
}

func TestRotationKeepsConfiguredFileCount(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "app.log")
	w, err := NewRotatingWriter(path, 10, 3)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if _, err := w.Write([]byte("aaaa")); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("bbbbbb")); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, path); got != "aaaabbbbbb" {
		t.Fatalf("exact-limit write should not rotate: %q", got)
	}
	if _, err := w.Write([]byte("c")); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, path); got != "c" {
		t.Fatalf("after first rotation base=%q", got)
	}
	if got := readFile(t, path+".1"); got != "aaaabbbbbb" {
		t.Fatalf(".1=%q", got)
	}
	if _, err := w.Write([]byte("dddddddddd")); err != nil { // rotates base ("c") -> .1
		t.Fatal(err)
	}
	if got := readFile(t, path); got != "dddddddddd" {
		t.Fatalf("base=%q", got)
	}
	if got := readFile(t, path+".1"); got != "c" {
		t.Fatalf(".1=%q", got)
	}
	if got := readFile(t, path+".2"); got != "aaaabbbbbb" {
		t.Fatalf(".2=%q", got)
	}
	// One more rotation drops the oldest backup, keeping exactly 3 files total.
	if _, err := w.Write([]byte("e")); err != nil {
		t.Fatal(err)
	}
	writes := []string{"ffffffffff"} // rotates "e" -> .1 again
	for _, s := range writes {
		if _, err := w.Write([]byte(s)); err != nil {
			t.Fatal(err)
		}
	}
	entries, _ := os.ReadDir(dir)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if len(entries) != 3 {
		t.Fatalf("expected 3 files total (active + 2 backups), got %d: %v", len(entries), names)
	}
	if _, err := os.Stat(path + ".3"); !os.IsNotExist(err) {
		t.Fatalf("unexpected .3 file exists")
	}
	if got := readFile(t, path); got != "ffffffffff" {
		t.Fatalf("base=%q", got)
	}
	if got := readFile(t, path+".1"); got != "e" {
		t.Fatalf(".1=%q", got)
	}
	if got := readFile(t, path+".2"); got != "dddddddddd" {
		t.Fatalf(".2=%q", got)
	}
	if w.CurrentSize() != 10 {
		t.Fatalf("CurrentSize=%d, want 10", w.CurrentSize())
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("second Close should be no-op: %v", err)
	}
	if _, err := w.Write([]byte("late")); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("write after close err=%v, want os.ErrClosed", err)
	}
}

func TestRotationSingleFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "single.log")
	w, err := NewRotatingWriter(path, 5, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	_, _ = w.Write([]byte("12345"))
	_, _ = w.Write([]byte("678901"))
	if got := readFile(t, path); got != "678901" {
		t.Fatalf("maxFiles=1 base=%q", got)
	}
	if _, err := os.Stat(path + ".1"); !os.IsNotExist(err) {
		t.Fatalf("maxFiles=1 must not keep backups")
	}
}

func TestReopenAppendsToExistingSize(t *testing.T) {
	path := filepath.Join(t.TempDir(), "reopen.log")
	if err := os.WriteFile(path, []byte("12345678"), 0o600); err != nil {
		t.Fatal(err)
	}
	w, err := NewRotatingWriter(path, 10, 3)
	if err != nil {
		t.Fatal(err)
	}
	if w.CurrentSize() != 8 {
		t.Fatalf("initial size=%d, want 8", w.CurrentSize())
	}
	// Remaining budget is 2 bytes; a 3-byte write must rotate first.
	if _, err := w.Write([]byte("abc")); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, path); got != "abc" {
		t.Fatalf("base=%q", got)
	}
	if got := readFile(t, path+".1"); got != "12345678" {
		t.Fatalf(".1=%q", got)
	}
	_ = w.Close()
}

func TestConcurrentWritesAreSerialized(t *testing.T) {
	path := filepath.Join(t.TempDir(), "concurrent.log")
	w, err := NewRotatingWriter(path, 256, 3)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			line := fmt.Sprintf("goroutine-%02d: %s\n", id, strings.Repeat("x", 40))
			for i := 0; i < 50; i++ {
				if _, err := w.Write([]byte(line)); err != nil {
					t.Errorf("write: %v", err)
					return
				}
			}
		}(g)
	}
	wg.Wait()
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) < 1 || len(entries) > 3 {
		t.Fatalf("file count=%d, want 1..3", len(entries))
	}
	if info, err := os.Stat(path); err != nil || info.Size() > int64(256+len("goroutine-00: "+strings.Repeat("x", 40)+"\n")) {
		t.Fatalf("active file oversized or missing: %v", err)
	}
	// Every line in the active file must be intact (no interleaving within a Write).
	content := readFile(t, path)
	for _, line := range strings.Split(strings.TrimSpace(content), "\n") {
		if line == "" {
			continue
		}
		if !strings.HasPrefix(line, "goroutine-") || !strings.HasSuffix(line, strings.Repeat("x", 40)) {
			t.Fatalf("corrupted line in log: %q", line)
		}
	}
}