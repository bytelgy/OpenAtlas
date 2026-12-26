package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	_ "modernc.org/sqlite"

	"openatlas/internal/classifier"
	"openatlas/internal/model"
)

const (
	CurrentSchemaVersion = 3
	DefaultMaxRepos       = 25000
	DefaultSyncKeep       = 50
	DefaultBackupKeep     = 3
	DefaultCategoryKeep   = 25
)

var ErrNotFound = errors.New("not found")

// ErrRepoCapExceeded is returned when max-repos cannot be met without deleting
// favorites or protected minimum-coverage records.
type ErrRepoCapExceeded struct {
	Remaining int64
	Max       int
	Favorites int64
	Reason    string
}

func (e *ErrRepoCapExceeded) Error() string {
	if e.Reason != "" {
		return e.Reason
	}
	return fmt.Sprintf("repository cap not met: %d remaining > max %d (favorites=%d protected)", e.Remaining, e.Max, e.Favorites)
}

// ErrStorageBlocked is returned when the persisted total-budget/cap guard blocks writes.
var ErrStorageBlocked = errors.New("storage blocked: application data budget or repository cap exceeded")

// Store wraps the single SQLite database used by both local and server modes.
// All access goes through one connection (SetMaxOpenConns(1)) so WAL writes and
// maintenance operations are serialized and never hit SQLITE_BUSY.
type Store struct {
	db      *sql.DB
	path    string
	writeMu sync.Mutex
}

const schemaV1 = `
CREATE TABLE IF NOT EXISTS repos (
  id INTEGER PRIMARY KEY,
  full_name TEXT NOT NULL,
  owner TEXT NOT NULL DEFAULT '',
  name TEXT NOT NULL DEFAULT '',
  description TEXT NOT NULL DEFAULT '',
  html_url TEXT NOT NULL,
  language TEXT NOT NULL DEFAULT '',
  topics_json TEXT NOT NULL DEFAULT '[]',
  category TEXT NOT NULL DEFAULT 'other',
  resource_type TEXT NOT NULL DEFAULT 'project',
  stars INTEGER NOT NULL DEFAULT 0,
  forks INTEGER NOT NULL DEFAULT 0,
  open_issues INTEGER NOT NULL DEFAULT 0,
  license TEXT NOT NULL DEFAULT '',
  archived INTEGER NOT NULL DEFAULT 0,
  is_fork INTEGER NOT NULL DEFAULT 0,
  is_favorite INTEGER NOT NULL DEFAULT 0,
  favorite_at TEXT NOT NULL DEFAULT '',
  github_created_at TEXT NOT NULL DEFAULT '',
  github_updated_at TEXT NOT NULL DEFAULT '',
  github_pushed_at TEXT NOT NULL DEFAULT '',
  fetched_at TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL DEFAULT '',
  updated_at TEXT NOT NULL DEFAULT '',
  search_text TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_repos_category ON repos(category);
CREATE INDEX IF NOT EXISTS idx_repos_resource_type ON repos(resource_type);
CREATE INDEX IF NOT EXISTS idx_repos_language ON repos(language);
CREATE INDEX IF NOT EXISTS idx_repos_stars ON repos(stars DESC);
CREATE INDEX IF NOT EXISTS idx_repos_pushed ON repos(github_pushed_at DESC);
CREATE INDEX IF NOT EXISTS idx_repos_favorite ON repos(is_favorite, favorite_at);
CREATE INDEX IF NOT EXISTS idx_repos_archived ON repos(archived);

CREATE VIRTUAL TABLE IF NOT EXISTS repos_fts USING fts5(search_text, tokenize='trigram');

CREATE TRIGGER IF NOT EXISTS repos_ai AFTER INSERT ON repos BEGIN
  INSERT INTO repos_fts(rowid, search_text) VALUES (new.id, new.search_text);
END;
CREATE TRIGGER IF NOT EXISTS repos_ad AFTER DELETE ON repos BEGIN
  DELETE FROM repos_fts WHERE rowid = old.id;
END;
CREATE TRIGGER IF NOT EXISTS repos_au AFTER UPDATE ON repos BEGIN
  DELETE FROM repos_fts WHERE rowid = old.id;
  INSERT INTO repos_fts(rowid, search_text) VALUES (new.id, new.search_text);
END;

CREATE TABLE IF NOT EXISTS sync_runs (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  started_at TEXT NOT NULL,
  finished_at TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'running',
  trigger TEXT NOT NULL DEFAULT 'manual',
  queries_total INTEGER NOT NULL DEFAULT 0,
  queries_done INTEGER NOT NULL DEFAULT 0,
  requests INTEGER NOT NULL DEFAULT 0,
  repos_seen INTEGER NOT NULL DEFAULT 0,
  repos_upserted INTEGER NOT NULL DEFAULT 0,
  repos_new INTEGER NOT NULL DEFAULT 0,
  error_message TEXT NOT NULL DEFAULT '',
  next_retry_at TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_sync_runs_created ON sync_runs(id DESC);
`

const schemaV2 = `
ALTER TABLE repos ADD COLUMN last_reviewed_at TEXT NOT NULL DEFAULT '';
ALTER TABLE repos ADD COLUMN invalidated_at TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_repos_license ON repos(license);
CREATE INDEX IF NOT EXISTS idx_repos_fork ON repos(is_fork);
CREATE INDEX IF NOT EXISTS idx_repos_review ON repos(is_favorite, last_reviewed_at);
CREATE INDEX IF NOT EXISTS idx_repos_invalidated ON repos(invalidated_at);

ALTER TABLE sync_runs ADD COLUMN queries_failed INTEGER NOT NULL DEFAULT 0;
ALTER TABLE sync_runs ADD COLUMN queries_incomplete INTEGER NOT NULL DEFAULT 0;
ALTER TABLE sync_runs ADD COLUMN review_checked INTEGER NOT NULL DEFAULT 0;
ALTER TABLE sync_runs ADD COLUMN review_invalidated INTEGER NOT NULL DEFAULT 0;
ALTER TABLE sync_runs ADD COLUMN review_deferred INTEGER NOT NULL DEFAULT 0;
ALTER TABLE sync_runs ADD COLUMN maintenance_json TEXT NOT NULL DEFAULT '';

CREATE TABLE IF NOT EXISTS settings (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL DEFAULT ''
);
`

// schemaV3Indexes adds partial covering indexes for the hot catalog list paths:
// default star-sorted browse, category browse, favorites, updated-time filters and
// short-keyword relevance search all restrict to archived=0 AND is_fork=0.
// Without these, SQLite walks the generic is_fork/archived index, re-reads the wide
// repos rows and sorts the whole visible catalog (including deep-page offsets).
// They are built in one transaction and followed by ANALYZE repos so sqlite_stat1
// lets the planner actually pick them on upgraded databases.
var schemaV3Indexes = []string{
	`CREATE INDEX IF NOT EXISTS idx_repos_default_stars ON repos(stars DESC, id ASC) WHERE archived=0 AND is_fork=0`,
	`CREATE INDEX IF NOT EXISTS idx_repos_default_category_stars ON repos(category, stars DESC, id ASC) WHERE archived=0 AND is_fork=0`,
	`CREATE INDEX IF NOT EXISTS idx_repos_default_fav_stars ON repos(is_favorite, stars DESC, id ASC) WHERE archived=0 AND is_fork=0`,
	`CREATE INDEX IF NOT EXISTS idx_repos_default_pushed ON repos(COALESCE(NULLIF(github_pushed_at,''), github_updated_at) DESC, stars DESC, id ASC) WHERE archived=0 AND is_fork=0`,
	`CREATE INDEX IF NOT EXISTS idx_repos_default_search_rank ON repos(search_text, full_name, topics_json, stars, id) WHERE archived=0 AND is_fork=0`,
}

// Open opens (creating if needed) the SQLite store and applies migrations.
// backupDir, when non-empty, receives a pre-migration backup for existing databases.
func Open(path, backupDir string) (*Store, error) {
	if path == "" {
		return nil, errors.New("database path is empty")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o750); err != nil {
		return nil, fmt.Errorf("create db dir: %w", err)
	}
	info, statErr := os.Stat(abs)
	existed := statErr == nil && info.Size() > 0

	dsn := "file:" + filepath.ToSlash(abs) + "?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)

	s := &Store{db: db, path: abs}
	for _, p := range []string{
		"PRAGMA journal_mode=WAL",
		"PRAGMA synchronous=NORMAL",
		"PRAGMA busy_timeout=5000",
		"PRAGMA foreign_keys=ON",
		"PRAGMA temp_store=MEMORY",
		"PRAGMA cache_size=-8000",
		"PRAGMA wal_autocheckpoint=1000",
	} {
		if _, err := db.Exec(p); err != nil {
			db.Close()
			return nil, fmt.Errorf("pragma %q: %w", p, err)
		}
	}

	if err := s.migrate(existed, backupDir); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Path() string { return s.path }

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate(existed bool, backupDir string) error {
	if _, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		return err
	}
	var version int
	if err := s.db.QueryRow(`SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&version); err != nil {
		return err
	}
	if version >= CurrentSchemaVersion {
		return nil
	}
	if existed && version > 0 && backupDir != "" {
		if err := os.MkdirAll(backupDir, 0o750); err != nil {
			return fmt.Errorf("create pre-migration backup dir: %w", err)
		}
		dest := filepath.Join(backupDir, fmt.Sprintf("pre-migrate-v%d-%s.db", version, time.Now().Format("20060102-150405.000")))
		if err := s.vacuumInto(dest); err != nil {
			return fmt.Errorf("pre-migration backup: %w", err)
		}
	}
	if version < 1 {
		if _, err := s.db.Exec(schemaV1); err != nil {
			return fmt.Errorf("apply schema v1: %w", err)
		}
		if _, err := s.db.Exec(`INSERT INTO schema_migrations(version, applied_at) VALUES (1, ?)`, nowRFC3339()); err != nil {
			return err
		}
		version = 1
	}
	if version < 2 {
		if _, err := s.db.Exec(schemaV2); err != nil {
			return fmt.Errorf("apply schema v2: %w", err)
		}
		if err := s.reclassifyAndEnrichV2(); err != nil {
			return fmt.Errorf("migrate v2 data: %w", err)
		}
		if _, err := s.db.Exec(`INSERT INTO schema_migrations(version, applied_at) VALUES (2, ?)`, nowRFC3339()); err != nil {
			return err
		}
		version = 2
	}
	if version < 3 {
		if err := s.applySchemaV3(); err != nil {
			return fmt.Errorf("apply schema v3: %w", err)
		}
		if _, err := s.db.Exec(`INSERT INTO schema_migrations(version, applied_at) VALUES (3, ?)`, nowRFC3339()); err != nil {
			return err
		}
	}
	return nil
}

// applySchemaV3 builds the partial covering indexes atomically and refreshes
// planner statistics for repos in the same transaction (much faster than one
// autocommit per DDL statement during an in-place upgrade).
func (s *Store) applySchemaV3() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, stmt := range schemaV3Indexes {
		if _, err := tx.Exec(stmt); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`ANALYZE repos`); err != nil {
		return err
	}
	return tx.Commit()
}

// reclassifyAndEnrichV2 recalculates category/resource_type/search_text with the
// expanded taxonomy and fills the review timestamps for existing rows. Favorites
// and user state are preserved.
func (s *Store) reclassifyAndEnrichV2() error {
	ctx := context.Background()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	type row struct {
		id                             int64
		fullName, name, desc, lang, topicsJS string
		cat, res, search, lic, fetched string
	}
	rows, err := tx.Query(`SELECT id, full_name, name, description, language, topics_json, category, resource_type, search_text, license, fetched_at FROM repos`)
	if err != nil {
		return err
	}
	var all []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.fullName, &r.name, &r.desc, &r.lang, &r.topicsJS, &r.cat, &r.res, &r.search, &r.lic, &r.fetched); err != nil {
			rows.Close()
			return err
		}
		all = append(all, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	upd, err := tx.PrepareContext(ctx, `UPDATE repos SET category=?, resource_type=?, search_text=?, license=?, last_reviewed_at=CASE WHEN last_reviewed_at='' THEN fetched_at ELSE last_reviewed_at END WHERE id=?`)
	if err != nil {
		return err
	}
	defer upd.Close()
	for _, r := range all {
		var topics []string
		_ = json.Unmarshal([]byte(r.topicsJS), &topics)
		cat, res := classifier.Classify(r.name, topics, r.desc, r.lang)
		lic := normalizeLicense(r.lic)
		search := buildSearchText(r.fullName, r.desc, r.lang, topics, cat, res, lic)
		if _, err := upd.ExecContext(ctx, cat, res, search, lic, r.id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func nowRFC3339() string { return time.Now().UTC().Format(time.RFC3339) }

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func buildSearchText(fullName, desc, language string, topics []string, category, resourceType, license string) string {
	parts := []string{
		strings.ReplaceAll(strings.ReplaceAll(fullName, "/", " "), "-", " "),
		desc,
		language,
		strings.Join(topics, " "),
		category,
		resourceType,
		classifier.SearchTextLabels(category, resourceType),
		license,
	}
	return strings.ToLower(strings.Join(parts, " "))
}

func truncateRunes(s string, max int) string {
	s = strings.TrimSpace(s)
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:max]))
}

// normalizeLicense keeps GitHub's license signal without inventing legal meaning:
// absent/NOASSERTION -> "" (unknown), "Other"/"OTHER" -> "Other", SPDX/name trimmed.
func normalizeLicense(s string) string {
	s = truncateRunes(s, 64)
	switch {
	case s == "":
		return ""
	case strings.EqualFold(s, "NOASSERTION"):
		return ""
	case strings.EqualFold(s, "Other"):
		return "Other"
	default:
		return s
	}
}

// NormalizeRawRepo validates and canonicalizes an incoming GitHub repo. It returns
// ok=false when the ID/full name is invalid; html_url is always rebuilt as the exact
// https://github.com/<owner>/<repo> matching full_name.
func NormalizeRawRepo(r model.RawRepo, now string) (model.RawRepo, bool) {
	if r.ID <= 0 {
		return r, false
	}
	owner, name, ok := model.SplitFullName(r.FullName)
	if !ok {
		return r, false
	}
	if !model.ValidGitHubURLForRepo(r.HTMLURL, owner+"/"+name) {
		return r, false
	}
	r.Owner, r.Name = owner, name
	r.FullName = owner + "/" + name
	r.HTMLURL = "https://github.com/" + owner + "/" + name
	r.Description = truncateRunes(strings.ReplaceAll(strings.ReplaceAll(r.Description, "\r", " "), "\n", " "), 600)
	r.Language = truncateRunes(r.Language, 50)
	r.License = normalizeLicense(r.License)
	cleanTopics := make([]string, 0, len(r.Topics))
	seen := map[string]bool{}
	for _, t := range r.Topics {
		t = strings.ToLower(truncateRunes(strings.TrimPrefix(strings.TrimSpace(t), "#"), 35))
		if t == "" || seen[t] {
			continue
		}
		seen[t] = true
		cleanTopics = append(cleanTopics, t)
		if len(cleanTopics) >= 20 {
			break
		}
	}
	r.Topics = cleanTopics
	for _, p := range []*string{&r.GitHubCreated, &r.GitHubUpdated, &r.GitHubPushed} {
		*p = truncateRunes(*p, 40)
	}
	if strings.TrimSpace(r.FetchedAt) == "" {
		r.FetchedAt = now
	} else {
		r.FetchedAt = truncateRunes(r.FetchedAt, 40)
	}
	return r, true
}

func normalizeTopicsJSON(topics []string) (string, []string) {
	clean := make([]string, 0, len(topics))
	seen := map[string]bool{}
	for _, t := range topics {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		key := strings.ToLower(t)
		if seen[key] {
			continue
		}
		seen[key] = true
		clean = append(clean, t)
	}
	b, _ := json.Marshal(clean)
	return string(b), clean
}

// UpsertRepos inserts or updates repositories, preserving favorite flags. Classification
// is applied deterministically here so every ingestion path shares one rule set.
// A successful upsert is also a successful existence check, so last_reviewed_at is
// refreshed and any prior invalidation is cleared.
func (s *Store) UpsertRepos(raws []model.RawRepo) (upserted int, created int, err error) {
	if len(raws) == 0 {
		return 0, 0, nil
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	ctx := context.Background()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()
	now := nowRFC3339()
	ins, err := tx.PrepareContext(ctx, `INSERT OR IGNORE INTO repos
		(id, full_name, owner, name, description, html_url, language, topics_json, category, resource_type,
		 stars, forks, open_issues, license, archived, is_fork, is_favorite, favorite_at,
		 github_created_at, github_updated_at, github_pushed_at, fetched_at, created_at, updated_at, search_text,
		 last_reviewed_at, invalidated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,0,'',?,?,?,?,?,?,?,?, '')`)
	if err != nil {
		return 0, 0, err
	}
	defer ins.Close()
	upd, err := tx.PrepareContext(ctx, `UPDATE repos SET
		full_name=?, owner=?, name=?, description=?, html_url=?, language=?, topics_json=?, category=?, resource_type=?,
		stars=?, forks=?, open_issues=?, license=?, archived=?, is_fork=?,
		github_created_at=?, github_updated_at=?, github_pushed_at=?, fetched_at=?, updated_at=?, search_text=?,
		last_reviewed_at=?, invalidated_at=''
		WHERE id=?`)
	if err != nil {
		return 0, 0, err
	}
	defer upd.Close()

	seenIDs := make(map[int64]bool, len(raws))
	for _, orig := range raws {
		r, ok := NormalizeRawRepo(orig, now)
		if !ok {
			continue
		}
		if seenIDs[r.ID] {
			continue
		}
		seenIDs[r.ID] = true
		topicsJSON, topics := normalizeTopicsJSON(r.Topics)
		category, resourceType := classifier.Classify(r.Name, topics, r.Description, r.Language)
		searchText := buildSearchText(r.FullName, r.Description, r.Language, topics, category, resourceType, r.License)
		fetchedAt := r.FetchedAt
		if fetchedAt == "" {
			fetchedAt = now
		}
		res, err := ins.ExecContext(ctx,
			r.ID, r.FullName, r.Owner, r.Name, r.Description, r.HTMLURL, r.Language, topicsJSON, category, resourceType,
			r.Stars, r.Forks, r.OpenIssues, r.License, boolInt(r.Archived), boolInt(r.IsFork),
			r.GitHubCreated, r.GitHubUpdated, r.GitHubPushed, fetchedAt, now, now, searchText, fetchedAt)
		if err != nil {
			return 0, 0, fmt.Errorf("insert repo %d: %w", r.ID, err)
		}
		if n, _ := res.RowsAffected(); n == 1 {
			created++
			upserted++
			continue
		}
		if _, err := upd.ExecContext(ctx,
			r.FullName, r.Owner, r.Name, r.Description, r.HTMLURL, r.Language, topicsJSON, category, resourceType,
			r.Stars, r.Forks, r.OpenIssues, r.License, boolInt(r.Archived), boolInt(r.IsFork),
			r.GitHubCreated, r.GitHubUpdated, r.GitHubPushed, fetchedAt, now, searchText, fetchedAt, r.ID); err != nil {
			return 0, 0, fmt.Errorf("update repo %d: %w", r.ID, err)
		}
		upserted++
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, err
	}
	return upserted, created, nil
}

// InsertReposBatch inserts many repositories in multi-row INSERT OR IGNORE
// statements. It is intended for the one-time embedded seed bootstrap when the
// database is empty: row-by-row Exec calls cost ~1.5 ms each with the pure-Go
// SQLite driver, while 30-row batches insert thousands of rows in well under a
// second. Existing rows are never modified (including favorite flags).
// It returns the number of rows actually inserted and the number of valid rows
// skipped because their ID already existed.
func (s *Store) InsertReposBatch(raws []model.RawRepo) (inserted int, skipped int, err error) {
	if len(raws) == 0 {
		return 0, 0, nil
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	ctx := context.Background()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()
	now := nowRFC3339()
	rows := make([][]any, 0, len(raws))
	seenIDs := make(map[int64]bool, len(raws))
	for _, orig := range raws {
		r, ok := NormalizeRawRepo(orig, now)
		if !ok {
			continue
		}
		if seenIDs[r.ID] {
			continue
		}
		seenIDs[r.ID] = true
		topicsJSON, topics := normalizeTopicsJSON(r.Topics)
		category, resourceType := classifier.Classify(r.Name, topics, r.Description, r.Language)
		searchText := buildSearchText(r.FullName, r.Description, r.Language, topics, category, resourceType, r.License)
		fetchedAt := r.FetchedAt
		if fetchedAt == "" {
			fetchedAt = now
		}
		rows = append(rows, []any{
			r.ID, r.FullName, r.Owner, r.Name, r.Description, r.HTMLURL, r.Language, topicsJSON, category, resourceType,
			r.Stars, r.Forks, r.OpenIssues, r.License, boolInt(r.Archived), boolInt(r.IsFork),
			r.GitHubCreated, r.GitHubUpdated, r.GitHubPushed, fetchedAt, now, now, searchText, fetchedAt,
		})
	}
	const chunkSize = 30
	const placeholders = "(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,0,'',?,?,?,?,?,?,?,?, '')"
	for start := 0; start < len(rows); start += chunkSize {
		end := start + chunkSize
		if end > len(rows) {
			end = len(rows)
		}
		var sb strings.Builder
		sb.WriteString(`INSERT OR IGNORE INTO repos
			(id, full_name, owner, name, description, html_url, language, topics_json, category, resource_type,
			 stars, forks, open_issues, license, archived, is_fork, is_favorite, favorite_at,
			 github_created_at, github_updated_at, github_pushed_at, fetched_at, created_at, updated_at, search_text,
			 last_reviewed_at, invalidated_at)
			VALUES `)
		args := make([]any, 0, (end-start)*25)
		for i := start; i < end; i++ {
			if i > start {
				sb.WriteByte(',')
			}
			sb.WriteString(placeholders)
			args = append(args, rows[i]...)
		}
		res, err := tx.ExecContext(ctx, sb.String(), args...)
		if err != nil {
			return 0, 0, fmt.Errorf("batch insert repos: %w", err)
		}
		if n, _ := res.RowsAffected(); n > 0 {
			inserted += int(n)
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, err
	}
	return inserted, len(rows) - inserted, nil
}

// escapeLike escapes LIKE wildcards using backslash as the escape character.
func escapeLike(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `%`, `\%`)
	s = strings.ReplaceAll(s, `_`, `\_`)
	return s
}

func splitQueryWords(q string) []string {
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" {
		return nil
	}
	q = strings.NewReplacer("\"", " ", "'", " ", "\x00", " ").Replace(q)
	fields := strings.Fields(q)
	if len(fields) > 8 {
		fields = fields[:8]
	}
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		f = strings.TrimSpace(f)
		if f != "" && utf8.ValidString(f) {
			out = append(out, f)
		}
	}
	return out
}

// UsesFTS reports whether a query is routed to the FTS5 trigram index (all words >= 3 runes).
func UsesFTS(q string) bool {
	words := splitQueryWords(q)
	if len(words) == 0 {
		return false
	}
	for _, w := range words {
		if utf8.RuneCountInString(w) < 3 {
			return false
		}
	}
	return true
}

// BuildFTSQuery builds a quoted AND query safe for FTS5 MATCH.
func BuildFTSQuery(q string) string {
	words := splitQueryWords(q)
	quoted := make([]string, 0, len(words))
	for _, w := range words {
		quoted = append(quoted, `"`+strings.ReplaceAll(w, `"`, `""`)+`"`)
	}
	return strings.Join(quoted, " ")
}

func scanRepo(scanner interface{ Scan(...any) error }) (model.Repo, error) {
	var r model.Repo
	var topicsJSON string
	var archived, fork, fav int
	err := scanner.Scan(
		&r.ID, &r.FullName, &r.Owner, &r.Name, &r.Description, &r.HTMLURL, &r.Language, &topicsJSON,
		&r.Category, &r.ResourceType, &r.Stars, &r.Forks, &r.OpenIssues, &r.License,
		&archived, &fork, &fav, &r.FavoriteAt, &r.LastReviewedAt, &r.InvalidatedAt,
		&r.GitHubCreated, &r.GitHubUpdated, &r.GitHubPushed, &r.FetchedAt,
	)
	if err != nil {
		return r, err
	}
	r.Archived = archived == 1
	r.IsFork = fork == 1
	r.IsFavorite = fav == 1
	_ = json.Unmarshal([]byte(topicsJSON), &r.Topics)
	if r.Topics == nil {
		r.Topics = []string{}
	}
	r.CategoryLabel = classifier.CategoryLabel(r.Category)
	r.ResourceLabel = classifier.ResourceLabel(r.ResourceType)
	return r, nil
}

const repoColumns = `r.id, r.full_name, r.owner, r.name, r.description, r.html_url, r.language, r.topics_json,
	r.category, r.resource_type, r.stars, r.forks, r.open_issues, r.license,
	r.archived, r.is_fork, r.is_favorite, r.favorite_at, r.last_reviewed_at, r.invalidated_at,
	r.github_created_at, r.github_updated_at, r.github_pushed_at, r.fetched_at`

// ListRepos executes filtered, sorted, paginated search. Queries where every word has
// >= 3 runes use the FTS5 trigram index (AND across words); any shorter word falls back
// to a multi-term LIKE scan, which is required because trigram cannot index < 3 runes.
func (s *Store) ListRepos(q model.ListQuery) (model.RepoList, error) {
	res := model.RepoList{Items: []model.Repo{}, Page: q.Page, PageSize: q.PageSize, Query: q}
	if q.Page < 1 {
		q.Page = 1
	}
	if q.PageSize < 1 {
		q.PageSize = 24
	}
	if q.PageSize > 100 {
		q.PageSize = 100
	}
	words := splitQueryWords(q.Q)
	fts := len(words) > 0 && UsesFTS(q.Q)

	var join string
	var selectArgs, whereArgs, orderArgs []any
	var where []string

	if len(words) > 0 {
		if fts {
			join = ` JOIN (SELECT rowid, bm25(repos_fts) AS rank FROM repos_fts WHERE repos_fts MATCH ?) f ON f.rowid = r.id`
			selectArgs = append(selectArgs, BuildFTSQuery(q.Q))
		} else {
			for _, w := range words {
				where = append(where, `r.search_text LIKE ? ESCAPE '\'`)
				whereArgs = append(whereArgs, "%"+escapeLike(w)+"%")
			}
		}
	}
	if q.Category != "" {
		where = append(where, `r.category = ?`)
		whereArgs = append(whereArgs, q.Category)
	}
	if q.ResourceType != "" {
		where = append(where, `r.resource_type = ?`)
		whereArgs = append(whereArgs, q.ResourceType)
	}
	if q.Language != "" {
		where = append(where, `r.language = ?`)
		whereArgs = append(whereArgs, q.Language)
	}
	switch strings.ToLower(strings.TrimSpace(q.License)) {
	case "":
		// no constraint
	case "unknown":
		where = append(where, `r.license = ''`)
	case "other":
		where = append(where, `r.license = 'Other' COLLATE NOCASE`)
	default:
		where = append(where, `r.license = ? COLLATE NOCASE`)
		whereArgs = append(whereArgs, strings.TrimSpace(q.License))
	}
	if q.MinStars > 0 {
		where = append(where, `r.stars >= ?`)
		whereArgs = append(whereArgs, q.MinStars)
	}
	if q.UpdatedDays > 0 {
		cutoff := time.Now().UTC().AddDate(0, 0, -q.UpdatedDays).Format(time.RFC3339)
		where = append(where, `COALESCE(NULLIF(r.github_pushed_at,''), r.github_updated_at) >= ?`)
		whereArgs = append(whereArgs, cutoff)
	}
	switch q.Archived {
	case "only":
		where = append(where, `r.archived = 1`)
	case "include":
		// no constraint
	default:
		where = append(where, `r.archived = 0`)
	}
	switch q.Fork {
	case "only":
		where = append(where, `r.is_fork = 1`)
	case "include":
		// no constraint
	default:
		// Product default: exclude forks unless explicitly requested.
		where = append(where, `r.is_fork = 0`)
	}
	if q.Favorite {
		where = append(where, `r.is_favorite = 1`)
	}
	whereSQL := ""
	if len(where) > 0 {
		whereSQL = " WHERE " + strings.Join(where, " AND ")
	}

	orderSQL := ""
	effectiveSort := q.Sort
	if effectiveSort == "" {
		if len(words) > 0 {
			effectiveSort = "relevance"
		} else {
			effectiveSort = "stars"
		}
	}
	if effectiveSort == "relevance" && len(words) == 0 {
		effectiveSort = "stars"
	}
	switch effectiveSort {
	case "relevance":
		if fts {
			// rank is bm25 (lower is better); tie break by stars then id.
			orderSQL = ` ORDER BY f.rank ASC, r.stars DESC, r.id ASC`
		} else {
			// Prefer hits in name, then topics, then description, then popularity.
			first := words[0]
			pat := "%" + escapeLike(first) + "%"
			orderSQL = ` ORDER BY CASE WHEN r.full_name LIKE ? ESCAPE '\' THEN 0 ELSE 1 END,
				CASE WHEN r.topics_json LIKE ? ESCAPE '\' THEN 0 ELSE 1 END,
				r.stars DESC, r.id ASC`
			orderArgs = append(orderArgs, pat, pat)
		}
	case "pushed":
		orderSQL = ` ORDER BY COALESCE(NULLIF(r.github_pushed_at,''), r.github_updated_at) DESC, r.stars DESC, r.id ASC`
	case "name":
		orderSQL = ` ORDER BY r.full_name COLLATE NOCASE ASC, r.id ASC`
	default: // stars
		orderSQL = ` ORDER BY r.stars DESC, r.id ASC`
	}

	baseArgs := make([]any, 0, len(selectArgs)+len(whereArgs)+len(orderArgs))
	baseArgs = append(baseArgs, selectArgs...)
	baseArgs = append(baseArgs, whereArgs...)

	// Short-keyword relevance search (any word < 3 runes) cannot use FTS5 trigram.
	// With no other filters on the default archived=0/fork=0 view, scan the
	// covering rank index once to get the ordered IDs and the total via
	// COUNT(*) OVER(), then fetch only the page's rows by primary key. Only an
	// out-of-range page falls back to the separate COUNT query. Selecting the
	// wide repo columns inside the window query would make SQLite materialize
	// every matching row, so keep the window query ID-only.
	fastShortRank := !fts && len(words) > 0 && effectiveSort == "relevance" &&
		q.Category == "" && q.ResourceType == "" && q.Language == "" &&
		strings.TrimSpace(q.License) == "" && q.MinStars <= 0 && q.UpdatedDays <= 0 && !q.Favorite &&
		q.Archived != "only" && q.Archived != "include" &&
		q.Fork != "only" && q.Fork != "include"
	var total int64
	if fastShortRank {
		offset := (q.Page - 1) * q.PageSize
		args := append([]any{}, whereArgs...)
		args = append(args, orderArgs...)
		args = append(args, q.PageSize, offset)
		idSQL := `SELECT r.id, COUNT(*) OVER() AS __total FROM repos r INDEXED BY idx_repos_default_search_rank` + whereSQL + orderSQL + ` LIMIT ? OFFSET ?`
		rows, err := s.db.Query(idSQL, args...)
		if err != nil {
			return res, fmt.Errorf("list repos (short rank ids): %w", err)
		}
		ids := make([]int64, 0, q.PageSize)
		var rowTotal int64
		for rows.Next() {
			var id, rt int64
			if err := rows.Scan(&id, &rt); err != nil {
				rows.Close()
				return res, err
			}
			if rowTotal == 0 {
				rowTotal = rt
			}
			ids = append(ids, id)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return res, err
		}
		rows.Close()
		if len(ids) > 0 {
			placeholders := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
			fetchArgs := make([]any, len(ids))
			for i, id := range ids {
				fetchArgs[i] = id
			}
			frows, err := s.db.Query(`SELECT `+repoColumns+` FROM repos r WHERE r.id IN (`+placeholders+`)`, fetchArgs...)
			if err != nil {
				return res, fmt.Errorf("list repos (short rank fetch): %w", err)
			}
			byID := make(map[int64]model.Repo, len(ids))
			for frows.Next() {
				r, err := scanRepo(frows)
				if err != nil {
					frows.Close()
					return res, err
				}
				byID[r.ID] = r
			}
			if err := frows.Err(); err != nil {
				frows.Close()
				return res, err
			}
			frows.Close()
			for _, id := range ids {
				if r, ok := byID[id]; ok {
					res.Items = append(res.Items, r)
				}
			}
			totalPages := (rowTotal + int64(q.PageSize) - 1) / int64(q.PageSize)
			res.Total = rowTotal
			res.Page = q.Page
			res.PageSize = q.PageSize
			res.TotalPages = totalPages
			res.Query = q
			return res, nil
		}
		// Empty window page: either zero matches or OFFSET past the end; get the
		// exact total with one count so pagination metadata stays identical.
		countSQL := `SELECT COUNT(*) FROM repos r` + whereSQL
		if err := s.db.QueryRow(countSQL, whereArgs...).Scan(&total); err != nil {
			return res, fmt.Errorf("count repos: %w", err)
		}
		totalPages := int64(0)
		if total > 0 {
			totalPages = (total + int64(q.PageSize) - 1) / int64(q.PageSize)
		}
		res.Total = total
		res.Page = q.Page
		res.PageSize = q.PageSize
		res.TotalPages = totalPages
		res.Query = q
		return res, nil
	}

	countSQL := `SELECT COUNT(*) FROM repos r` + join + whereSQL
	if err := s.db.QueryRow(countSQL, baseArgs...).Scan(&total); err != nil {
		return res, fmt.Errorf("count repos: %w", err)
	}
	totalPages := int64(0)
	if total > 0 {
		totalPages = (total + int64(q.PageSize) - 1) / int64(q.PageSize)
	}
	res.Total = total
	res.Page = q.Page
	res.PageSize = q.PageSize
	res.TotalPages = totalPages
	res.Query = q
	if total == 0 || int64(q.Page) > totalPages {
		return res, nil
	}

	args := append([]any{}, baseArgs...)
	args = append(args, orderArgs...)
	args = append(args, q.PageSize, (q.Page-1)*q.PageSize)
	querySQL := `SELECT ` + repoColumns + ` FROM repos r` + join + whereSQL + orderSQL + ` LIMIT ? OFFSET ?`
	rows, err := s.db.Query(querySQL, args...)
	if err != nil {
		return res, fmt.Errorf("list repos: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		r, err := scanRepo(rows)
		if err != nil {
			return res, err
		}
		res.Items = append(res.Items, r)
	}
	if err := rows.Err(); err != nil {
		return res, err
	}
	return res, nil
}

// GetRepo returns one repository or ErrNotFound.
func (s *Store) GetRepo(id int64) (*model.Repo, error) {
	row := s.db.QueryRow(`SELECT `+repoColumns+` FROM repos r WHERE r.id = ?`, id)
	r, err := scanRepo(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// SetFavorite toggles the favorite flag. Automatic cleanup never removes favorites.
// Adding a favorite is refused while the persisted storage/cap guard is blocked;
// removing a favorite is always allowed so the user can recover space.
func (s *Store) SetFavorite(id int64, favorite bool) (*model.Repo, error) {
	if favorite {
		if blocked, reason, err := s.StorageBlocked(); err != nil {
			return nil, err
		} else if blocked {
			return nil, fmt.Errorf("%w: %s", ErrStorageBlocked, reason)
		}
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	now := nowRFC3339()
	if favorite {
		res, err := s.db.Exec(`UPDATE repos SET is_favorite = 1, favorite_at = ? WHERE id = ?`, now, id)
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil, ErrNotFound
		}
	} else {
		res, err := s.db.Exec(`UPDATE repos SET is_favorite = 0, favorite_at = '' WHERE id = ?`, id)
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil, ErrNotFound
		}
	}
	return s.GetRepo(id)
}

// CountRepos returns total and favorite counts.
func (s *Store) CountRepos() (total, favorites int64, err error) {
	err = s.db.QueryRow(`SELECT COUNT(*), COALESCE(SUM(is_favorite),0) FROM repos`).Scan(&total, &favorites)
	return
}

// Facets returns ordered category/resource counts (including zeros) and top languages.
func (s *Store) Facets() (categories []model.FacetValue, resourceTypes []model.FacetValue, languages []model.FacetValue, err error) {
	counts := map[string]int64{}
	rows, err := s.db.Query(`SELECT category, COUNT(*) FROM repos GROUP BY category`)
	if err != nil {
		return nil, nil, nil, err
	}
	for rows.Next() {
		var k string
		var n int64
		if err := rows.Scan(&k, &n); err != nil {
			rows.Close()
			return nil, nil, nil, err
		}
		counts[k] = n
	}
	rows.Close()
	for _, c := range classifier.Categories {
		categories = append(categories, model.FacetValue{Value: c.ID, Label: c.Label, Count: counts[c.ID]})
	}
	counts = map[string]int64{}
	rows, err = s.db.Query(`SELECT resource_type, COUNT(*) FROM repos GROUP BY resource_type`)
	if err != nil {
		return nil, nil, nil, err
	}
	for rows.Next() {
		var k string
		var n int64
		if err := rows.Scan(&k, &n); err != nil {
			rows.Close()
			return nil, nil, nil, err
		}
		counts[k] = n
	}
	rows.Close()
	for _, c := range classifier.ResourceTypes {
		resourceTypes = append(resourceTypes, model.FacetValue{Value: c.ID, Label: c.Label, Count: counts[c.ID]})
	}
	lrows, err := s.db.Query(`SELECT language, COUNT(*) AS n FROM repos WHERE language <> '' GROUP BY language ORDER BY n DESC, language COLLATE NOCASE ASC LIMIT 60`)
	if err != nil {
		return nil, nil, nil, err
	}
	defer lrows.Close()
	languages = []model.FacetValue{}
	for lrows.Next() {
		var f model.FacetValue
		if err := lrows.Scan(&f.Value, &f.Count); err != nil {
			return nil, nil, nil, err
		}
		f.Label = f.Value
		languages = append(languages, f)
	}
	return categories, resourceTypes, languages, lrows.Err()
}

