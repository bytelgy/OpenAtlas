package server

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestValidatePassword(t *testing.T) {
	cases := []struct {
		pw  string
		ok  bool
	}{
		{"", false},
		{"            ", false},
		{"short", false},
		{"12345678901", false},
		{"123456789012", true},
		{"密码密码密码密码", false}, // 8 runes
		{"密码密码密码密码密码密码", true}, // 12 runes
		{strings.Repeat("a", 256), true},
		{strings.Repeat("a", 257), false},
	}
	for _, c := range cases {
		err := ValidatePassword(c.pw)
		if (err == nil) != c.ok {
			t.Errorf("ValidatePassword(len=%d, runes=%d) err=%v, want ok=%v", len(c.pw), len([]rune(c.pw)), err, c.ok)
		}
	}
}

func TestHashAndVerifyPassword(t *testing.T) {
	if _, err := HashPassword("too-short"); err == nil {
		t.Fatal("expected error hashing short password")
	}
	pw := "correct horse battery staple"
	h1, err := HashPassword(pw)
	if err != nil {
		t.Fatal(err)
	}
	h2, err := HashPassword(pw)
	if err != nil {
		t.Fatal(err)
	}
	if h1 == h2 {
		t.Fatal("two hashes of same password should use different salts")
	}
	if !strings.HasPrefix(h1, "$argon2id$v=19$m=65536,t=3,p=2$") {
		t.Fatalf("unexpected PHC prefix: %q", h1)
	}
	if strings.Contains(h1, pw) {
		t.Fatal("hash contains plaintext password")
	}
	ok, err := VerifyPassword(h1, pw)
	if err != nil || !ok {
		t.Fatalf("VerifyPassword correct = %v, %v", ok, err)
	}
	ok, err = VerifyPassword(h1, pw+"x")
	if err != nil || ok {
		t.Fatalf("VerifyPassword wrong = %v, %v", ok, err)
	}
	for _, bad := range []string{"", "plain", "$argon2i$v=19$m=65536,t=3,p=2$AAAA$AAAA", "$argon2id$v=19$m=0,t=3,p=2$AAAAAAAAAAAAAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"} {
		if _, err := VerifyPassword(bad, pw); err == nil {
			t.Errorf("expected error for malformed hash %q", bad)
		}
	}
}

func TestAuthFileRoundTripAndPermissions(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "auth.json")
	if _, err := LoadAuthFile(path); !errors.Is(err, ErrAuthNotConfigured) {
		t.Fatalf("missing file err=%v, want ErrAuthNotConfigured", err)
	}
	if err := WriteAuthFile(path, "admin", "short"); err == nil {
		t.Fatal("weak password must be rejected")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("auth.json must not be created on weak password")
	}
	pw := "S3cure-Admin-Pass!"
	if err := WriteAuthFile(path, "  admin  ", pw); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	if strings.Contains(string(raw), pw) {
		t.Fatal("auth.json contains plaintext password")
	}
	if info, err := os.Stat(path); err == nil {
		if info.Mode().Perm()&0o077 != 0 && os.PathSeparator != '\\' {
			t.Errorf("auth.json permissions too open: %v", info.Mode().Perm())
		}
	}
	cfg, err := LoadAuthFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Username != "admin" || cfg.Version != 1 || cfg.CreatedAt == "" {
		t.Fatalf("cfg=%+v", cfg)
	}
	if !cfg.CheckCredentials("admin", pw) {
		t.Fatal("correct credentials rejected")
	}
	if cfg.CheckCredentials("Admin", pw) || cfg.CheckCredentials("admin", pw+"x") || cfg.CheckCredentials("", "") {
		t.Fatal("wrong credentials accepted")
	}
	// Blank username defaults to admin.
	path2 := filepath.Join(dir, "sub", "auth2.json")
	if err := WriteAuthFile(path2, "   ", pw); err != nil {
		t.Fatal(err)
	}
	cfg2, _ := LoadAuthFile(path2)
	if cfg2 == nil || cfg2.Username != "admin" {
		t.Fatalf("default username wrong: %+v", cfg2)
	}
	if err := WriteAuthFile(path2, "bad\nname", pw); err == nil {
		t.Fatal("username with newline must be rejected")
	}
	// Corrupt / wrong version auth files.
	badDir := t.TempDir()
	for name, body := range map[string]string{
		"corrupt.json":  `{not json`,
		"v2.json":       `{"version":2,"username":"admin","password_hash":"x"}`,
		"badhash.json":  `{"version":1,"username":"admin","password_hash":"plain"}`,
		"nouser.json":   `{"version":1,"username":"","password_hash":"x"}`,
	} {
		p := filepath.Join(badDir, name)
		_ = os.WriteFile(p, []byte(body), 0o600)
		if _, err := LoadAuthFile(p); !errors.Is(err, ErrInvalidAuthFile) {
			t.Errorf("%s: err=%v, want ErrInvalidAuthFile", name, err)
		}
	}
	var _ = json.Marshal
}

func TestSessionManagerLifecycle(t *testing.T) {
	now := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	m := NewSessionManager(time.Hour)
	m.now = func() time.Time { return now }

	s, err := m.Create("admin", "admin")
	if err != nil {
		t.Fatal(err)
	}
	if len(s.ID) != 43 || len(s.CSRF) != 64 || s.User != "admin" || s.Role != "admin" {
		t.Fatalf("session shape wrong: idlen=%d csrflen=%d", len(s.ID), len(s.CSRF))
	}
	if !s.ExpiresAt.Equal(now.Add(time.Hour)) {
		t.Fatalf("expires=%s", s.ExpiresAt)
	}
	got, ok := m.Get(s.ID)
	if !ok || got.ID != s.ID {
		t.Fatal("Get failed")
	}
	// Returned session must be a copy.
	got.User = "hacker"
	again, _ := m.Get(s.ID)
	if again.User != "admin" {
		t.Fatal("session store returned mutable pointer")
	}
	if _, ok := m.Get(""); ok {
		t.Fatal("empty id must not resolve")
	}
	if _, ok := m.Get("nonexistent"); ok {
		t.Fatal("unknown id must not resolve")
	}
	now = now.Add(59 * time.Minute)
	if _, ok := m.Get(s.ID); !ok {
		t.Fatal("session expired early")
	}
	now = now.Add(2 * time.Minute)
	if _, ok := m.Get(s.ID); ok {
		t.Fatal("expired session still valid")
	}
	// Cleanup counts expired sessions.
	s2, _ := m.Create("u", "owner")
	now = now.Add(2 * time.Hour)
	s3, _ := m.Create("u2", "owner") // triggers gcLocked(now) and removes s2
	if _, ok := m.Get(s2.ID); ok {
		t.Fatal("s2 should have been cleaned up")
	}
	if _, ok := m.Get(s3.ID); !ok {
		t.Fatal("fresh session missing")
	}
	m.Delete(s3.ID)
	if _, ok := m.Get(s3.ID); ok {
		t.Fatal("Delete did not remove session")
	}
	// Concurrent creation yields unique IDs.
	var wg sync.WaitGroup
	ids := make(chan string, 64)
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ss, err := m.Create("c", "owner")
			if err != nil {
				t.Errorf("Create: %v", err)
				return
			}
			ids <- ss.ID
		}()
	}
	wg.Wait()
	close(ids)
	seen := map[string]bool{}
	for id := range ids {
		if seen[id] {
			t.Fatal("duplicate session id generated")
		}
		seen[id] = true
	}
	if len(seen) != 64 {
		t.Fatalf("unique ids=%d, want 64", len(seen))
	}
}

func TestLoginLimiterLockoutAndReset(t *testing.T) {
	now := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	l := NewLoginLimiter(5, 5*time.Minute, 5*time.Minute)
	l.now = func() time.Time { return now }
	ip := "203.0.113.7"
	if ok, _ := l.Allow(ip); !ok {
		t.Fatal("fresh IP should be allowed")
	}
	for i := 1; i <= 4; i++ {
		l.RecordFailure(ip)
		if ok, _ := l.Allow(ip); !ok {
			t.Fatalf("blocked after only %d failures", i)
		}
	}
	l.RecordFailure(ip) // 5th
	ok, retry := l.Allow(ip)
	if ok || retry != 5*time.Minute {
		t.Fatalf("after 5 failures: allow=%v retry=%s", ok, retry)
	}
	// Other IPs are unaffected.
	if ok, _ := l.Allow("198.51.100.2"); !ok {
		t.Fatal("other IP blocked")
	}
	now = now.Add(4 * time.Minute)
	if ok, retry := l.Allow(ip); ok || retry != time.Minute {
		t.Fatalf("mid-lockout: allow=%v retry=%s", ok, retry)
	}
	now = now.Add(time.Minute + time.Second)
	if ok, _ := l.Allow(ip); !ok {
		t.Fatal("IP should be unblocked after lockout expires")
	}
	// A successful login clears failures.
	l.RecordFailure(ip)
	l.RecordFailure(ip)
	l.RecordSuccess(ip)
	for i := 0; i < 4; i++ {
		l.RecordFailure(ip)
	}
	if ok, _ := l.Allow(ip); !ok {
		t.Fatal("failure counter was not reset by RecordSuccess")
	}
	// Failures spread beyond the window reset the counter.
	now = now.Add(6 * time.Minute)
	l.RecordFailure(ip)
	if ok, _ := l.Allow(ip); !ok {
		t.Fatal("should be allowed after window reset")
	}
}