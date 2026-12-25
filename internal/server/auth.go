package server

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/argon2"

	"openatlas/internal/fileperm"
)

var (
	ErrAuthNotConfigured = errors.New("auth.json is not configured; run the passwd command first")
	ErrInvalidAuthFile   = errors.New("invalid auth.json")
)

// Argon2id parameters (OWASP-recommended: 19 MiB+; we use 64 MiB, t=3, p=2).
const (
	argonTime    uint32 = 3
	argonMemory  uint32 = 64 * 1024
	argonThreads uint8  = 2
	argonKeyLen  uint32 = 32
	argonSaltLen        = 16
)

// AuthConfig is persisted to auth.json (never contains plaintext passwords).
type AuthConfig struct {
	Version      int    `json:"version"`
	Username     string `json:"username"`
	PasswordHash string `json:"password_hash"`
	CreatedAt    string `json:"created_at"`
}

func randomBytes(n int) ([]byte, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	return b, nil
}

func randomToken(nBytes int) (string, error) {
	b, err := randomBytes(nBytes)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func randomHex(nBytes int) (string, error) {
	b, err := randomBytes(nBytes)
	if err != nil {
		return "", err
	}
	const hexdigits = "0123456789abcdef"
	out := make([]byte, nBytes*2)
	for i, c := range b {
		out[i*2] = hexdigits[c>>4]
		out[i*2+1] = hexdigits[c&0x0f]
	}
	return string(out), nil
}

func HashPassword(password string) (string, error) {
	if err := ValidatePassword(password); err != nil {
		return "", err
	}
	salt, err := randomBytes(argonSaltLen)
	if err != nil {
		return "", err
	}
	hash := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemory, argonTime, argonThreads,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(hash)), nil
}

// ValidatePassword enforces a minimum length of 12 characters (max 256 bytes).
func ValidatePassword(password string) error {
	if len(strings.TrimSpace(password)) == 0 {
		return errors.New("password must not be blank")
	}
	if len([]rune(password)) < 12 {
		return errors.New("password must be at least 12 characters")
	}
	if len(password) > 256 {
		return errors.New("password must be at most 256 bytes")
	}
	return nil
}

func parsePHC(encoded string) (timeCost, memory uint32, threads uint8, salt, hash []byte, err error) {
	parts := strings.Split(encoded, "$")
	// ["", "argon2id", "v=19", "m=...,t=...,p=...", salt, hash]
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" {
		return 0, 0, 0, nil, nil, ErrInvalidAuthFile
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return 0, 0, 0, nil, nil, ErrInvalidAuthFile
	}
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &timeCost, &threads); err != nil {
		return 0, 0, 0, nil, nil, ErrInvalidAuthFile
	}
	if memory == 0 || memory > 1024*1024 || timeCost == 0 || timeCost > 20 || threads == 0 || threads > 16 {
		return 0, 0, 0, nil, nil, ErrInvalidAuthFile
	}
	salt, err = base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) < 8 {
		return 0, 0, 0, nil, nil, ErrInvalidAuthFile
	}
	hash, err = base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(hash) < 16 {
		return 0, 0, 0, nil, nil, ErrInvalidAuthFile
	}
	return timeCost, memory, threads, salt, hash, nil
}

// VerifyPassword checks a password against a PHC-format Argon2id hash in constant time.
func VerifyPassword(encoded, password string) (bool, error) {
	t, m, p, salt, hash, err := parsePHC(encoded)
	if err != nil {
		return false, err
	}
	got := argon2.IDKey([]byte(password), salt, t, m, p, uint32(len(hash)))
	return subtle.ConstantTimeCompare(got, hash) == 1, nil
}

// WriteAuthFile hashes password and atomically writes auth.json with 0600 permissions.
func WriteAuthFile(path, username, password string) error {
	username = strings.TrimSpace(username)
	if username == "" {
		username = "admin"
	}
	if len(username) > 64 || strings.ContainsAny(username, "\r\n\t") {
		return errors.New("username must be 1-64 characters without control characters")
	}
	hash, err := HashPassword(password)
	if err != nil {
		return err
	}
	cfg := AuthConfig{Version: 1, Username: username, PasswordHash: hash, CreatedAt: time.Now().UTC().Format(time.RFC3339)}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".auth-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	_ = tmp.Chmod(0o600)
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	return fileperm.SecureFile(path)
}

// LoadAuthFile loads and validates auth.json.
func LoadAuthFile(path string) (*AuthConfig, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrAuthNotConfigured
		}
		return nil, err
	}
	var cfg AuthConfig
	if err := json.Unmarshal(b, &cfg); err != nil {
		return nil, ErrInvalidAuthFile
	}
	if cfg.Version != 1 || strings.TrimSpace(cfg.Username) == "" {
		return nil, ErrInvalidAuthFile
	}
	if _, _, _, _, _, err := parsePHC(cfg.PasswordHash); err != nil {
		return nil, ErrInvalidAuthFile
	}
	return &cfg, nil
}

// CheckCredentials runs Argon2id unconditionally and compares username in constant time.
func (a *AuthConfig) CheckCredentials(username, password string) bool {
	ok, err := VerifyPassword(a.PasswordHash, password)
	if err != nil {
		return false
	}
	userOK := subtle.ConstantTimeCompare([]byte(username), []byte(a.Username)) == 1
	return ok && userOK
}

// Session is an in-memory authenticated session with a per-session CSRF token.
type Session struct {
	ID        string
	User      string
	Role      string
	CSRF      string
	CreatedAt time.Time
	ExpiresAt time.Time
}

// MaxSessions bounds the number of concurrent in-memory sessions. When the
// limit is reached the oldest session is evicted so session creation cannot be
// used to grow memory without bound.
const MaxSessions = 64

type SessionManager struct {
	mu          sync.Mutex
	sessions    map[string]*Session
	ttl         time.Duration
	now         func() time.Time
	lastGC      time.Time
	maxSessions int
}

func NewSessionManager(ttl time.Duration) *SessionManager {
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	return &SessionManager{sessions: map[string]*Session{}, ttl: ttl, now: time.Now, maxSessions: MaxSessions}
}

// SetMaxSessions overrides the session cap (used by tests). Non-positive values
// restore the default.
func (m *SessionManager) SetMaxSessions(n int) {
	m.mu.Lock()
	if n <= 0 {
		n = MaxSessions
	}
	m.maxSessions = n
	m.mu.Unlock()
}

// Count returns the number of live sessions.
func (m *SessionManager) Count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.sessions)
}

func (m *SessionManager) ttlOrDefault() time.Duration {
	if m.ttl <= 0 {
		return 24 * time.Hour
	}
	return m.ttl
}

func (m *SessionManager) nowTime() time.Time {
	if m.now != nil {
		return m.now()
	}
	return time.Now()
}

func (m *SessionManager) gcLocked(now time.Time) {
	if now.Sub(m.lastGC) < 5*time.Minute {
		return
	}
	for id, s := range m.sessions {
		if !now.Before(s.ExpiresAt) {
			delete(m.sessions, id)
		}
	}
	m.lastGC = now
}

// Create issues a new random session; ID is 32 bytes (base64url), CSRF 32 bytes (hex).
func (m *SessionManager) Create(user, role string) (*Session, error) {
	id, err := randomToken(32)
	if err != nil {
		return nil, err
	}
	csrf, err := randomHex(32)
	if err != nil {
		return nil, err
	}
	now := m.nowTime().UTC()
	s := &Session{ID: id, User: user, Role: role, CSRF: csrf, CreatedAt: now, ExpiresAt: now.Add(m.ttlOrDefault())}
	m.mu.Lock()
	for sid, old := range m.sessions {
		if !now.Before(old.ExpiresAt) {
			delete(m.sessions, sid)
		}
	}
	limit := m.maxSessions
	if limit <= 0 {
		limit = MaxSessions
	}
	for len(m.sessions) >= limit {
		var oldestID string
		var oldest time.Time
		for sid, old := range m.sessions {
			if oldestID == "" || old.CreatedAt.Before(oldest) {
				oldestID, oldest = sid, old.CreatedAt
			}
		}
		if oldestID == "" {
			break
		}
		delete(m.sessions, oldestID)
	}
	m.sessions[id] = s
	m.gcLocked(now)
	m.mu.Unlock()
	return s, nil
}

// Get returns a valid (non-expired) session copy.
func (m *SessionManager) Get(id string) (*Session, bool) {
	if id == "" {
		return nil, false
	}
	now := m.nowTime().UTC()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.gcLocked(now)
	s, ok := m.sessions[id]
	if !ok {
		return nil, false
	}
	if !now.Before(s.ExpiresAt) {
		delete(m.sessions, id)
		return nil, false
	}
	cp := *s
	return &cp, true
}

func (m *SessionManager) Delete(id string) {
	m.mu.Lock()
	delete(m.sessions, id)
	m.mu.Unlock()
}

// Cleanup removes expired sessions and returns how many were removed.
func (m *SessionManager) Cleanup() int {
	now := m.nowTime().UTC()
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for id, s := range m.sessions {
		if !now.Before(s.ExpiresAt) {
			delete(m.sessions, id)
			n++
		}
	}
	m.lastGC = now
	return n
}

// LoginLimiter blocks an IP for a lockout window after maxFailures consecutive failures.
type LoginLimiter struct {
	mu          sync.Mutex
	entries     map[string]*limitEntry
	maxFailures int
	window      time.Duration
	lockout     time.Duration
	now         func() time.Time
}

type limitEntry struct {
	failures    int
	firstFail   time.Time
	blockedUntil time.Time
}

func NewLoginLimiter(maxFailures int, window, lockout time.Duration) *LoginLimiter {
	if maxFailures <= 0 {
		maxFailures = 5
	}
	if window <= 0 {
		window = 5 * time.Minute
	}
	if lockout <= 0 {
		lockout = 5 * time.Minute
	}
	return &LoginLimiter{entries: map[string]*limitEntry{}, maxFailures: maxFailures, window: window, lockout: lockout, now: time.Now}
}

func (l *LoginLimiter) nowTime() time.Time {
	if l.now != nil {
		return l.now()
	}
	return time.Now()
}

// Allow reports whether the IP may attempt a login now; retryAfter is set when blocked.
func (l *LoginLimiter) Allow(ip string) (bool, time.Duration) {
	now := l.nowTime()
	l.mu.Lock()
	defer l.mu.Unlock()
	e, ok := l.entries[ip]
	if !ok {
		return true, 0
	}
	if now.Before(e.blockedUntil) {
		return false, e.blockedUntil.Sub(now)
	}
	// Lockout expired or old window: reset stale entry.
	if !e.blockedUntil.IsZero() && !now.Before(e.blockedUntil) {
		delete(l.entries, ip)
		return true, 0
	}
	if now.Sub(e.firstFail) > l.window {
		delete(l.entries, ip)
	}
	return true, 0
}

// MaxLimiterEntries bounds the login-failure table. Stale entries are pruned
// first; if the table is still full the oldest entry is evicted so spoofed
// source addresses cannot grow memory without bound.
const MaxLimiterEntries = 4096

// RecordFailure increments consecutive failures and starts a lockout at maxFailures.
func (l *LoginLimiter) RecordFailure(ip string) {
	now := l.nowTime()
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.entries) >= MaxLimiterEntries {
		for k, v := range l.entries {
			if now.After(v.blockedUntil) && now.Sub(v.firstFail) > l.window {
				delete(l.entries, k)
			}
		}
		for len(l.entries) >= MaxLimiterEntries {
			var oldestKey string
			var oldest time.Time
			for k, v := range l.entries {
				if oldestKey == "" || v.firstFail.Before(oldest) {
					oldestKey, oldest = k, v.firstFail
				}
			}
			if oldestKey == "" {
				break
			}
			delete(l.entries, oldestKey)
		}
	}
	e, ok := l.entries[ip]
	if !ok || now.Sub(e.firstFail) > l.window {
		l.entries[ip] = &limitEntry{failures: 1, firstFail: now}
		return
	}
	e.failures++
	if e.failures >= l.maxFailures {
		e.blockedUntil = now.Add(l.lockout)
	}
}

// Count returns the number of tracked entries (used by tests).
func (l *LoginLimiter) Count() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.entries)
}

func (l *LoginLimiter) RecordSuccess(ip string) {
	l.mu.Lock()
	delete(l.entries, ip)
	l.mu.Unlock()
}