package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	_ "modernc.org/sqlite"

	"openatlas/internal/classifier"
	"openatlas/internal/model"
)

const (
	CurrentSchemaVersion = 1
	DefaultMaxRepos       = 25000
	DefaultSyncKeep       = 50
	DefaultBackupKeep     = 3
)

var ErrNotFound = errors.New("not found")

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
	}
	return nil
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
		license,
	}
	return strings.ToLower(strings.Join(parts, " "))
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
		 github_created_at, github_updated_at, github_pushed_at, fetched_at, created_at, updated_at, search_text)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,0,'',?,?,?,?,?,?,?)`)
	if err != nil {
		return 0, 0, err
	}
	defer ins.Close()
	upd, err := tx.PrepareContext(ctx, `UPDATE repos SET
		full_name=?, owner=?, name=?, description=?, html_url=?, language=?, topics_json=?, category=?, resource_type=?,
		stars=?, forks=?, open_issues=?, license=?, archived=?, is_fork=?,
		github_created_at=?, github_updated_at=?, github_pushed_at=?, fetched_at=?, updated_at=?, search_text=?
		WHERE id=?`)
	if err != nil {
		return 0, 0, err
	}
	defer upd.Close()

	seenIDs := make(map[int64]bool, len(raws))
	for _, r := range raws {
		if r.ID <= 0 || strings.TrimSpace(r.FullName) == "" || !model.ValidGitHubURL(r.HTMLURL) {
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
			r.GitHubCreated, r.GitHubUpdated, r.GitHubPushed, fetchedAt, now, now, searchText)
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
			r.GitHubCreated, r.GitHubUpdated, r.GitHubPushed, fetchedAt, now, searchText, r.ID); err != nil {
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
	for _, r := range raws {
		if r.ID <= 0 || strings.TrimSpace(r.FullName) == "" || !model.ValidGitHubURL(r.HTMLURL) {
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
			r.GitHubCreated, r.GitHubUpdated, r.GitHubPushed, fetchedAt, now, now, searchText,
		})
	}
	const chunkSize = 30
	const placeholders = "(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,0,'',?,?,?,?,?,?,?)"
	for start := 0; start < len(rows); start += chunkSize {
		end := start + chunkSize
		if end > len(rows) {
			end = len(rows)
		}
		var sb strings.Builder
		sb.WriteString(`INSERT OR IGNORE INTO repos
			(id, full_name, owner, name, description, html_url, language, topics_json, category, resource_type,
			 stars, forks, open_issues, license, archived, is_fork, is_favorite, favorite_at,
			 github_created_at, github_updated_at, github_pushed_at, fetched_at, created_at, updated_at, search_text)
			VALUES `)
		args := make([]any, 0, (end-start)*23)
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
		&archived, &fork, &fav, &r.FavoriteAt,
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
	r.archived, r.is_fork, r.is_favorite, r.favorite_at,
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

	var total int64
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

// SetFavorite toggles the favorite flag (never removed by automatic cleanup).
func (s *Store) SetFavorite(id int64, favorite bool) (*model.Repo, error) {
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

// StartSyncRun creates a running sync_runs row.
func (s *Store) StartSyncRun(trigger string, queriesTotal int, startedAt time.Time) (int64, error) {
	now := startedAt.UTC().Format(time.RFC3339)
	res, err := s.db.Exec(`INSERT INTO sync_runs(started_at, status, trigger, queries_total, created_at) VALUES (?, 'running', ?, ?, ?)`,
		now, trigger, queriesTotal, now)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// UpdateSyncRun writes progress counters; safe to call frequently.
func (s *Store) UpdateSyncRun(id int64, queriesDone, requests, seen, upserted, created int) error {
	_, err := s.db.Exec(`UPDATE sync_runs SET queries_done=?, requests=?, repos_seen=?, repos_upserted=?, repos_new=? WHERE id=?`,
		queriesDone, requests, seen, upserted, created, id)
	return err
}

// FinishSyncRun marks a run finished with final counters.
func (s *Store) FinishSyncRun(id int64, status, errorMessage, nextRetryAt string, finishedAt time.Time, queriesDone, requests, seen, upserted, created int) error {
	_, err := s.db.Exec(`UPDATE sync_runs SET status=?, error_message=?, next_retry_at=?, finished_at=?, queries_done=?, requests=?, repos_seen=?, repos_upserted=?, repos_new=? WHERE id=?`,
		status, errorMessage, nextRetryAt, finishedAt.UTC().Format(time.RFC3339), queriesDone, requests, seen, upserted, created, id)
	return err
}

// MarkStaleSyncRuns marks runs left in "running" from a previous process as failed (crash recovery).
func (s *Store) MarkStaleSyncRuns(now time.Time) (int64, error) {
	res, err := s.db.Exec(`UPDATE sync_runs SET status='failed', error_message='interrupted: process stopped before completion', finished_at=? WHERE status='running'`,
		now.UTC().Format(time.RFC3339))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// LastSyncRun returns the most recent sync run, or nil if none.
func (s *Store) LastSyncRun() (*model.SyncRun, error) {
	var r model.SyncRun
	err := s.db.QueryRow(`SELECT id, started_at, finished_at, status, trigger, queries_total, queries_done, requests, repos_seen, repos_upserted, repos_new, error_message, COALESCE(next_retry_at,'') FROM sync_runs ORDER BY id DESC LIMIT 1`).
		Scan(&r.ID, &r.StartedAt, &r.FinishedAt, &r.Status, &r.Trigger, &r.QueriesTotal, &r.QueriesDone, &r.Requests, &r.ReposSeen, &r.ReposUpserted, &r.ReposNew, &r.ErrorMessage, &r.NextRetryAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// LastSuccessSyncRun returns the most recent successful run (id + finished_at), or nil.
func (s *Store) LastSuccessSyncRun() (*model.SyncRun, error) {
	var r model.SyncRun
	err := s.db.QueryRow(`SELECT id, finished_at, status, trigger, started_at FROM sync_runs WHERE status='success' ORDER BY id DESC LIMIT 1`).
		Scan(&r.ID, &r.FinishedAt, &r.Status, &r.Trigger, &r.StartedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// PruneSyncRuns keeps only the newest keep rows.
func (s *Store) PruneSyncRuns(keep int) (int64, error) {
	if keep < 1 {
		keep = 1
	}
	res, err := s.db.Exec(`DELETE FROM sync_runs WHERE id NOT IN (SELECT id FROM sync_runs ORDER BY id DESC LIMIT ?)`, keep)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// PruneNonFavorite deletes up to limit non-favorite repos with the lowest stars (then oldest push),
// returning how many were removed. Favorites are never touched.
func (s *Store) PruneNonFavorite(limit int) (int64, error) {
	if limit <= 0 {
		return 0, nil
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	res, err := s.db.Exec(`DELETE FROM repos WHERE id IN (
		SELECT id FROM repos WHERE is_favorite = 0
		ORDER BY stars ASC, COALESCE(github_pushed_at,'') ASC, id ASC LIMIT ?)`, limit)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// TrimToMaxRepos removes the lowest-ranked non-favorites until at most max remain.
func (s *Store) TrimToMaxRepos(max int) (int64, error) {
	if max < 1 {
		return 0, nil
	}
	total, _, err := s.CountRepos()
	if err != nil {
		return 0, err
	}
	excess := int(total) - max
	if excess <= 0 {
		return 0, nil
	}
	return s.PruneNonFavorite(excess)
}

// DBFileSize returns the main database file size plus WAL file size in bytes.
func (s *Store) DBFileSize() int64 {
	var total int64
	if info, err := os.Stat(s.path); err == nil {
		total += info.Size()
	}
	if info, err := os.Stat(s.path + "-wal"); err == nil {
		total += info.Size()
	}
	return total
}

// MainFileSize returns only the main .db file size.
func (s *Store) MainFileSize() int64 {
	if info, err := os.Stat(s.path); err == nil {
		return info.Size()
	}
	return 0
}

// SoftLimitTrim shrinks the database when it exceeds limitBytes by deleting non-favorites
// and VACUUMing. Favorites are never removed. Returns total deleted and whether VACUUM ran.
func (s *Store) SoftLimitTrim(limitBytes int64) (removed int64, vacuumed bool, err error) {
	if limitBytes <= 0 {
		return 0, false, nil
	}
	for attempt := 0; attempt < 4; attempt++ {
		// Measure the real on-disk footprint (main file + WAL), since recent writes
		// may not have been checkpointed into the main file yet.
		if s.DBFileSize() <= limitBytes {
			break
		}
		total, favs, err := s.CountRepos()
		if err != nil {
			return removed, vacuumed, err
		}
		nonFav := total - favs
		if nonFav <= 0 {
			break
		}
		batch := int(nonFav) * 15 / 100
		if batch < 50 {
			batch = 50
		}
		if batch > int(nonFav) {
			batch = int(nonFav)
		}
		n, err := s.PruneNonFavorite(batch)
		if err != nil {
			return removed, vacuumed, err
		}
		removed += n
		if n == 0 {
			break
		}
		if err := s.Vacuum(); err != nil {
			return removed, vacuumed, err
		}
		vacuumed = true
	}
	return removed, vacuumed, nil
}

// Vacuum compacts the database and truncates the WAL.
func (s *Store) Vacuum() error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if _, err := s.db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		return err
	}
	if _, err := s.db.Exec(`VACUUM`); err != nil {
		return err
	}
	_, err := s.db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
	return err
}

// Optimize runs PRAGMA optimize and a passive WAL checkpoint.
func (s *Store) Optimize() error {
	if _, err := s.db.Exec(`PRAGMA optimize`); err != nil {
		return err
	}
	_, err := s.db.Exec(`PRAGMA wal_checkpoint(PASSIVE)`)
	return err
}

// IntegrityCheck runs SQLite's quick/full integrity check; returns "ok" on success.
func (s *Store) IntegrityCheck() (string, error) {
	var res string
	if err := s.db.QueryRow(`PRAGMA integrity_check`).Scan(&res); err != nil {
		return "", err
	}
	return res, nil
}

func (s *Store) vacuumInto(dest string) error {
	if _, err := os.Stat(dest); err == nil {
		return fmt.Errorf("backup destination already exists: %s", dest)
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o750); err != nil {
		return err
	}
	// VACUUM INTO accepts a bound parameter and produces a consistent compact snapshot.
	if _, err := s.db.Exec(`VACUUM INTO ?`, dest); err != nil {
		return err
	}
	return nil
}

// Backup creates a consistent snapshot in backupDir and rotates old snapshots (keep newest).
func (s *Store) Backup(backupDir string, keep int) (string, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if err := os.MkdirAll(backupDir, 0o750); err != nil {
		return "", err
	}
	base := fmt.Sprintf("openatlas-%s.db", time.Now().UTC().Format("20060102-150405.000"))
	dest := filepath.Join(backupDir, base)
	if err := s.vacuumInto(dest); err != nil {
		return "", err
	}
	if keep < 1 {
		keep = 1
	}
	pruneBackups(backupDir, keep)
	return dest, nil
}

func pruneBackups(dir string, keep int) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		n := e.Name()
		if strings.HasPrefix(n, "openatlas-") && strings.HasSuffix(n, ".db") {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	if len(names) <= keep {
		return
	}
	for _, n := range names[:len(names)-keep] {
		_ = os.Remove(filepath.Join(dir, n))
	}
}

// FTSStaleCount returns how many FTS rows do not match the repos table (diagnostics/tests).
func (s *Store) FTSStaleCount() (int, error) {
	var total, matched int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM repos`).Scan(&total); err != nil {
		return 0, err
	}
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM repos_fts f JOIN repos r ON r.id = f.rowid WHERE f.search_text = r.search_text`).Scan(&matched); err != nil {
		return 0, err
	}
	return int(math.Abs(float64(total - matched))), nil
}

// ResetFTS rebuilds the FTS index from repos (maintenance tool).
func (s *Store) ResetFTS() error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if _, err := s.db.Exec(`DELETE FROM repos_fts`); err != nil {
		return err
	}
	_, err := s.db.Exec(`INSERT INTO repos_fts(rowid, search_text) SELECT id, search_text FROM repos`)
	return err
}