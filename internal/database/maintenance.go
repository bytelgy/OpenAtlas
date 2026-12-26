package database

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"openatlas/internal/classifier"
	"openatlas/internal/model"
)

const (
	DefaultTotalBudgetMB   = 1024
	DefaultDBSoftLimitMB   = 700
	DefaultTotalBudgetBytes = int64(DefaultTotalBudgetMB) << 20
	DefaultDBSoftLimitBytes = int64(DefaultDBSoftLimitMB) << 20
)

// DataUsage is the full application data footprint under the data directory.
// It includes SQLite main/WAL/SHM, backups, application logs, temporary files and
// all other regular files; Docker json-file logs and journald live outside this
// directory and are bounded separately (see deploy/docker-compose.yml and docs).
type DataUsage struct {
	Total    int64
	DB       int64
	DBMain   int64
	DBWal    int64
	DBSHM    int64
	Backups  int64
	Logs     int64
	Other    int64
}

func categoryUsage(rel string) string {
	rel = filepath.ToSlash(rel)
	switch {
	case strings.HasPrefix(rel, "backups/"):
		return "backups"
	case strings.HasPrefix(rel, "logs/"):
		return "logs"
	case rel == "openatlas.db" || strings.HasPrefix(rel, "openatlas.db-"):
		return "db"
	default:
		return "other"
	}
}

// DataUsage walks dataDir and sums every regular file. Symlinks are ignored so a
// link cannot hide or inflate usage.
func (s *Store) DataUsage(dataDir string) (DataUsage, error) {
	var u DataUsage
	if strings.TrimSpace(dataDir) == "" {
		dataDir = filepath.Dir(s.path)
	}
	err := filepath.WalkDir(dataDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dataDir, path)
		if err != nil {
			return nil
		}
		size := info.Size()
		u.Total += size
		switch categoryUsage(rel) {
		case "backups":
			u.Backups += size
		case "logs":
			u.Logs += size
		case "db":
			u.DB += size
			base := filepath.Base(rel)
			switch {
			case base == "openatlas.db":
				u.DBMain += size
			case strings.HasSuffix(base, "-wal"):
				u.DBWal += size
			case strings.HasSuffix(base, "-shm"):
				u.DBSHM += size
			}
		default:
			u.Other += size
		}
		return nil
	})
	if err != nil {
		return u, err
	}
	return u, nil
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

// protectedCategoryIDs returns the top keepPerCategory non-favorite, non-invalidated
// repositories per category by stars. These records are the minimum domain coverage
// that normal cleanup must not remove.
func (s *Store) protectedCategoryIDs(keepPerCategory int) (map[int64]bool, error) {
	protected := map[int64]bool{}
	if keepPerCategory <= 0 {
		return protected, nil
	}
	rows, err := s.db.Query(`SELECT id FROM (
		SELECT id, ROW_NUMBER() OVER (PARTITION BY category ORDER BY stars DESC, COALESCE(github_pushed_at,'') DESC, id ASC) AS rn
		FROM repos WHERE is_favorite = 0 AND invalidated_at = ''
	) WHERE rn <= ?`, keepPerCategory)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		protected[id] = true
	}
	return protected, rows.Err()
}

// pruneNonFavoriteProtected deletes up to limit non-favorite repos, prioritizing
// confirmed-invalidated records, then lowest stars, oldest push and lowest id.
// Favorites are never touched; top keepPerCategory records per category are kept.
func (s *Store) pruneNonFavoriteProtected(limit int, keepPerCategory int) (int64, error) {
	if limit <= 0 {
		return 0, nil
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	protected, err := s.protectedCategoryIDs(keepPerCategory)
	if err != nil {
		return 0, err
	}
	rows, err := s.db.Query(`SELECT id FROM repos WHERE is_favorite = 0
		ORDER BY CASE WHEN invalidated_at <> '' THEN 0 ELSE 1 END,
		stars ASC, COALESCE(github_pushed_at,'') ASC, id ASC`)
	if err != nil {
		return 0, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		if protected[id] {
			continue
		}
		ids = append(ids, id)
		if len(ids) >= limit {
			break
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()
	var removed int64
	for start := 0; start < len(ids); start += 400 {
		end := start + 400
		if end > len(ids) {
			end = len(ids)
		}
		chunk := ids[start:end]
		ph := strings.TrimSuffix(strings.Repeat("?,", len(chunk)), ",")
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		res, err := s.db.Exec(`DELETE FROM repos WHERE is_favorite = 0 AND id IN (`+ph+`)`, args...)
		if err != nil {
			return removed, err
		}
		n, _ := res.RowsAffected()
		removed += n
	}
	return removed, nil
}

// PruneNonFavorite deletes up to limit non-favorite repos with the lowest value,
// prioritizing invalidated records; favorites are never touched.
func (s *Store) PruneNonFavorite(limit int) (int64, error) {
	return s.pruneNonFavoriteProtected(limit, 0)
}

// effectiveCategoryKeep limits category protection so small explicit max-repo caps
// remain reachable (e.g. max=10 cannot protect 19*25 rows).
func effectiveCategoryKeep(max, desired int) int {
	if max <= 0 || desired <= 0 {
		return 0
	}
	per := max / len(classifier.Categories)
	if per < desired {
		desired = per
	}
	if desired < 0 {
		desired = 0
	}
	return desired
}

// TrimToMaxReposProtected removes low-value non-favorites down to max while keeping
// favorites and up to desiredKeep top records per category. When the cap cannot be
// met without deleting protected records it returns ErrRepoCapExceeded instead of
// reporting success.
func (s *Store) TrimToMaxReposProtected(max, desiredKeep int) (int64, error) {
	if max < 1 {
		return 0, nil
	}
	total, _, err := s.CountRepos()
	if err != nil {
		return 0, err
	}
	if total <= int64(max) {
		return 0, nil
	}
	keep := effectiveCategoryKeep(max, desiredKeep)
	excess := int(total) - max
	removed, err := s.pruneNonFavoriteProtected(excess, keep)
	if err != nil {
		return removed, err
	}
	var favs int64
	total, favs, err = s.CountRepos()
	if err != nil {
		return removed, err
	}
	if total > int64(max) {
		reason := fmt.Sprintf("仓库数量 %d 仍超过上限 %d（收藏 %d 条及领域最低保障记录不可删除）", total, max, favs)
		return removed, &ErrRepoCapExceeded{Remaining: total, Max: max, Favorites: favs, Reason: reason}
	}
	return removed, nil
}

// TrimToMaxRepos removes low-value non-favorites until at most max remain, preserving
// category floor coverage where feasible and returning an error if protected records
// alone exceed the cap.
func (s *Store) TrimToMaxRepos(max int) (int64, error) {
	return s.TrimToMaxReposProtected(max, DefaultCategoryKeep)
}

// SoftLimitTrim shrinks the database when it exceeds limitBytes by deleting
// non-favorites (respecting category floor) and VACUUMing. It returns an error when
// the soft target is still exceeded after cleanup instead of pretending success.
func (s *Store) SoftLimitTrim(limitBytes int64) (removed int64, vacuumed bool, err error) {
	if limitBytes <= 0 {
		return 0, false, nil
	}
	for attempt := 0; attempt < 8; attempt++ {
		if s.DBFileSize() <= limitBytes {
			return removed, vacuumed, nil
		}
		total, favs, e := s.CountRepos()
		if e != nil {
			return removed, vacuumed, e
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
		n, e := s.pruneNonFavoriteProtected(batch, DefaultCategoryKeep)
		if e != nil {
			return removed, vacuumed, e
		}
		removed += n
		if n == 0 {
			break
		}
		if e := s.Vacuum(); e != nil {
			return removed, vacuumed, e
		}
		vacuumed = true
	}
	if s.DBFileSize() <= limitBytes {
		return removed, vacuumed, nil
	}
	return removed, vacuumed, &ErrRepoCapExceeded{Reason: fmt.Sprintf("database soft limit not met: %d bytes > %d bytes", s.DBFileSize(), limitBytes)}
}

// Vacuum compacts the database and truncates the WAL. SQLite is configured with
// temp_store=MEMORY, so VACUUM's temporary b-tree stays in RAM (bounded by the
// container memory limit) and does not create unaccounted temp files in dataDir.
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

// Analyze refreshes sqlite_stat1 for repos so the query planner picks the
// partial covering indexes added in schema v3 (the planner will otherwise fall
// back to the generic archived/is_fork indexes and sort the whole visible catalog).
func (s *Store) Analyze() error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err := s.db.Exec(`ANALYZE repos`)
	return err
}

// Optimize refreshes planner statistics, runs PRAGMA optimize and a passive WAL checkpoint.
func (s *Store) Optimize() error {
	if _, err := s.db.Exec(`PRAGMA optimize`); err != nil {
		return err
	}
	if err := s.Analyze(); err != nil {
		return err
	}
	_, err := s.db.Exec(`PRAGMA wal_checkpoint(PASSIVE)`)
	return err
}

// IntegrityCheck runs SQLite's full integrity check; returns "ok" on success.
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

func verifySQLiteFile(path string) error {
	dsn := "file:" + filepath.ToSlash(path) + "?mode=ro&_pragma=busy_timeout(5000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return err
	}
	defer db.Close()
	var check string
	if err := db.QueryRow(`PRAGMA quick_check`).Scan(&check); err != nil {
		return err
	}
	if check != "ok" {
		return fmt.Errorf("quick_check=%s", check)
	}
	var n int64
	if err := db.QueryRow(`SELECT COUNT(*) FROM repos`).Scan(&n); err != nil {
		return err
	}
	return nil
}

func listBackupFiles(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		n := e.Name()
		if strings.HasPrefix(n, "openatlas-") && strings.HasSuffix(n, ".db") {
			names = append(names, filepath.Join(dir, n))
		}
	}
	sort.Strings(names)
	return names
}

// lastValidBackup returns the newest backup file that passes quick_check and has
// a readable repos table, or "" if none is valid.
func lastValidBackup(files []string) string {
	for i := len(files) - 1; i >= 0; i-- {
		if verifySQLiteFile(files[i]) == nil {
			return files[i]
		}
	}
	return ""
}

type backupOutcome struct {
	File         string
	Removed      int64
	RemoveErrors []string
	Skipped      string
	Err          string
}

func clampBackupKeep(keep int) int {
	if keep < 1 {
		keep = 1
	}
	if keep > DefaultBackupKeep {
		keep = DefaultBackupKeep
	}
	return keep
}

// backupInternal creates a verified snapshot while respecting the total budget.
// It never deletes the last existing valid backup; old backups are deleted before
// creation only if needed for headroom and only while keeping at least one; the new
// snapshot is verified before it replaces/rotates anything older.
func (s *Store) backupInternal(backupDir string, keep int, budget int64, dataDir string) backupOutcome {
	var out backupOutcome
	keep = clampBackupKeep(keep)
	if strings.TrimSpace(dataDir) == "" {
		dataDir = filepath.Dir(s.path)
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if err := os.MkdirAll(backupDir, 0o750); err != nil {
		out.Err = fmt.Sprintf("create backup dir: %v", err)
		return out
	}
	if err := s.checkpointLocked(); err != nil {
		out.Err = fmt.Sprintf("checkpoint before backup: %v", err)
		return out
	}
	existing := listBackupFiles(backupDir)
	estimate := s.MainFileSize()
	usage, err := s.DataUsage(dataDir)
	if err != nil {
		out.Err = fmt.Sprintf("measure data dir: %v", err)
		return out
	}
	if budget > 0 {
		// Free old snapshots if needed, but always keep the newest valid backup.
		for usage.Total+estimate > budget && len(existing) > 1 {
			keepFile := lastValidBackup(existing)
			oldest := existing[0]
			if keepFile == "" {
				keepFile = existing[len(existing)-1]
			}
			if oldest == keepFile {
				break
			}
			if err := os.Remove(oldest); err != nil {
				out.RemoveErrors = append(out.RemoveErrors, fmt.Sprintf("remove old backup %s: %v", filepath.Base(oldest), err))
				break
			}
			out.Removed++
			existing = existing[1:]
			usage, _ = s.DataUsage(dataDir)
		}
		if usage.Total+estimate > budget {
			out.Skipped = fmt.Sprintf("insufficient total budget for backup: total=%d estimate=%d budget=%d", usage.Total, estimate, budget)
			return out
		}
	}
	now := time.Now().UTC()
	base := fmt.Sprintf("openatlas-%s.db", now.Format("20060102-150405.000"))
	finalPath := filepath.Join(backupDir, base)
	tmpPath := finalPath + ".tmp"
	_ = os.Remove(tmpPath)
	if err := s.vacuumInto(tmpPath); err != nil {
		_ = os.Remove(tmpPath)
		out.Err = fmt.Sprintf("create backup: %v", err)
		return out
	}
	if err := verifySQLiteFile(tmpPath); err != nil {
		_ = os.Remove(tmpPath)
		out.Err = fmt.Sprintf("verify backup: %v", err)
		return out
	}
	if err := os.Rename(tmpPath, finalPath); err != nil {
		_ = os.Remove(tmpPath)
		out.Err = fmt.Sprintf("finalize backup: %v", err)
		return out
	}
	out.File = finalPath
	// Rotate only after the new verified snapshot is in place; keep the newest snapshot.
	files := listBackupFiles(backupDir)
	if len(files) > keep {
		for _, old := range files[:len(files)-keep] {
			if old == finalPath {
				continue
			}
			if err := os.Remove(old); err != nil {
				out.RemoveErrors = append(out.RemoveErrors, fmt.Sprintf("remove old backup %s: %v", filepath.Base(old), err))
				continue
			}
			out.Removed++
		}
	}
	return out
}

func (s *Store) checkpointLocked() error {
	_, err := s.db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
	return err
}

// Backup creates a verified snapshot with no explicit budget limit (kept for
// callers/tests) and reports rotation failures as an error instead of ignoring them.
func (s *Store) Backup(backupDir string, keep int) (string, error) {
	out := s.backupInternal(backupDir, keep, 0, "")
	if out.Err != "" {
		return "", errors.New(out.Err)
	}
	if out.Skipped != "" {
		return "", errors.New(out.Skipped)
	}
	if len(out.RemoveErrors) > 0 {
		return out.File, errors.New(strings.Join(out.RemoveErrors, "; "))
	}
	return out.File, nil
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
	diff := total - matched
	if diff < 0 {
		diff = -diff
	}
	return diff, nil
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

// MaintainOptions controls one complete maintenance/budget enforcement pass.
type MaintainOptions struct {
	DataDir         string
	MaxRepos        int
	TotalBudget     int64
	DBSoftLimit     int64
	BackupDir       string
	BackupKeep      int
	SyncKeep        int
	MinCategoryKeep int
	RunBackup       bool
	RunOptimize     bool
	RunIntegrity    bool
	// ForceVacuum runs VACUUM once after trimming even when the budget/soft limit
	// were not exceeded (used by the offline maint --vacuum flag).
	ForceVacuum bool
}

// Maintain enforces the repo cap and total data budget, rotates backups at most
// BackupKeep (<=3) within budget, checks/repairs FTS consistency and persists an
// honest report plus the write guard state.
func (s *Store) Maintain(opts MaintainOptions) (model.MaintenanceReport, error) {
	var rep model.MaintenanceReport
	now := time.Now().UTC().Format(time.RFC3339)
	rep.At = now
	dataDir := strings.TrimSpace(opts.DataDir)
	if dataDir == "" {
		dataDir = filepath.Dir(s.path)
	}
	maxRepos := opts.MaxRepos
	if maxRepos <= 0 {
		maxRepos = DefaultMaxRepos
	}
	budget := opts.TotalBudget
	if budget <= 0 {
		budget = DefaultTotalBudgetBytes
	}
	softLimit := opts.DBSoftLimit
	if softLimit <= 0 {
		softLimit = DefaultDBSoftLimitBytes
	}
	backupKeep := opts.BackupKeep
	if backupKeep <= 0 {
		backupKeep = DefaultBackupKeep
	}
	syncKeep := opts.SyncKeep
	if syncKeep <= 0 {
		syncKeep = DefaultSyncKeep
	}
	minKeep := opts.MinCategoryKeep
	if minKeep == 0 {
		minKeep = DefaultCategoryKeep
	}
	if minKeep < 0 {
		minKeep = 0
	}
	backupDir := opts.BackupDir
	if backupDir == "" {
		backupDir = filepath.Join(dataDir, "backups")
	}
	rep.MaxRepos = maxRepos
	rep.BudgetBytes = budget
	rep.DBSoftLimitBytes = softLimit

	usageBefore, err := s.DataUsage(dataDir)
	if err != nil {
		return rep, err
	}
	rep.TotalBytesBefore = usageBefore.Total
	rep.DBBytesBefore = usageBefore.DB

	addErr := func(msg string) {
		for _, e := range rep.Errors {
			if e == msg {
				return
			}
		}
		rep.Errors = append(rep.Errors, msg)
	}

	if syncKeep > 0 {
		n, err := s.PruneSyncRuns(syncKeep)
		if err != nil {
			return rep, err
		}
		rep.SyncRunsPruned = n
	}

	capErr := func() error {
		removed, err := s.TrimToMaxReposProtected(maxRepos, minKeep)
		rep.ReposTrimmed += removed
		return err
	}()
	capBlocked := false
	if capErr != nil {
		var ce *ErrRepoCapExceeded
		if errors.As(capErr, &ce) {
			capBlocked = true
			addErr(ce.Error())
		} else {
			return rep, capErr
		}
	}

	// Pre-trim old backups if the total budget is exceeded, always keeping the last
	// valid backup. This avoids deleting catalog rows just because old snapshots pile up.
	usage, err := s.DataUsage(dataDir)
	if err != nil {
		return rep, err
	}
	if usage.Total > budget {
		files := listBackupFiles(backupDir)
		keepFile := lastValidBackup(files)
		if keepFile == "" && len(files) > 0 {
			keepFile = files[len(files)-1]
		}
		for usage.Total > budget && len(files) > 1 {
			oldest := files[0]
			if oldest == keepFile {
				break
			}
			if err := os.Remove(oldest); err != nil {
				rep.BackupRemoveErrors = append(rep.BackupRemoveErrors, fmt.Sprintf("remove old backup %s: %v", filepath.Base(oldest), err))
				break
			}
			rep.BackupsRemoved++
			files = files[1:]
			usage, _ = s.DataUsage(dataDir)
		}
	}

	// Shrink the database while it can help the budget or soft limit.
	for attempt := 0; attempt < 8; attempt++ {
		usage, err = s.DataUsage(dataDir)
		if err != nil {
			return rep, err
		}
		overBudget := usage.Total > budget
		overSoft := usage.DB > softLimit
		if !overBudget && !overSoft {
			break
		}
		if overBudget {
			nonDB := usage.Total - usage.DB
			if nonDB >= budget {
				// Removing rows cannot bring total below budget when non-DB files alone
				// already exceed it.
				break
			}
		}
		total, favs, err := s.CountRepos()
		if err != nil {
			return rep, err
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
		n, err := s.pruneNonFavoriteProtected(batch, effectiveCategoryKeep(maxRepos, minKeep))
		if err != nil {
			return rep, err
		}
		rep.SoftLimitRemoved += n
		if n == 0 {
			break
		}
		if err := s.Vacuum(); err != nil {
			addErr(fmt.Sprintf("vacuum: %v", err))
			break
		}
		rep.Vacuumed = true
	}

	if opts.ForceVacuum && !rep.Vacuumed {
		if err := s.Vacuum(); err != nil {
			addErr(fmt.Sprintf("vacuum: %v", err))
		} else {
			rep.Vacuumed = true
		}
	}

	usage, err = s.DataUsage(dataDir)
	if err != nil {
		return rep, err
	}
	blocked := false
	var reasons []string
	if usage.Total > budget {
		blocked = true
		reasons = append(reasons, fmt.Sprintf("应用数据总量 %d 字节超过总预算 %d 字节；已清理可删除的非收藏低价值记录，收藏与领域最低保障记录不可删除", usage.Total, budget))
	}
	if capBlocked {
		blocked = true
		if capErr != nil {
			reasons = append(reasons, capErr.Error())
		}
	}
	blockReason := strings.Join(reasons, "；")

	if !blocked && opts.RunBackup {
		out := s.backupInternal(backupDir, backupKeep, budget, dataDir)
		rep.BackupsRemoved += out.Removed
		rep.BackupFile = out.File
		rep.BackupRemoveErrors = append(rep.BackupRemoveErrors, out.RemoveErrors...)
		if out.Err != "" {
			rep.BackupError = out.Err
			addErr("backup: " + out.Err)
		}
		if out.Skipped != "" {
			rep.BackupSkipped = out.Skipped
			addErr("backup skipped: " + out.Skipped)
		}
		for _, e := range out.RemoveErrors {
			addErr("backup rotation: " + e)
		}
	} else if blocked && opts.RunBackup {
		rep.BackupSkipped = "storage/cap guard active; existing backup kept, new backup skipped"
		rep.Notes = append(rep.Notes, rep.BackupSkipped)
	}

	if opts.RunOptimize {
		if err := s.Optimize(); err != nil {
			addErr("optimize: " + err.Error())
		}
	}

	// FTS consistency is part of every maintenance pass.
	stale, err := s.FTSStaleCount()
	if err != nil {
		addErr("fts check: " + err.Error())
	} else if stale > 0 {
		if rerr := s.ResetFTS(); rerr != nil {
			addErr("fts rebuild: " + rerr.Error())
		}
		stale, _ = s.FTSStaleCount()
		if stale > 0 {
			addErr(fmt.Sprintf("fts stale rows remain: %d", stale))
		} else {
			rep.Notes = append(rep.Notes, "FTS index rebuilt for consistency")
		}
	}
	rep.FTSStale = stale

	if opts.RunIntegrity {
		ic, ierr := s.IntegrityCheck()
		if ierr != nil {
			addErr("integrity check: " + ierr.Error())
		} else {
			rep.Integrity = ic
			if ic != "ok" {
				addErr("integrity check failed: " + ic)
			}
		}
	}

	usageAfter, err := s.DataUsage(dataDir)
	if err != nil {
		return rep, err
	}
	if usageAfter.Total > budget {
		blocked = true
		msg := fmt.Sprintf("应用数据总量 %d 字节超过总预算 %d 字节（备份/日志/数据库合计）", usageAfter.Total, budget)
		if !strings.Contains(blockReason, "超过总预算") {
			reasons = append(reasons, msg)
			blockReason = strings.Join(reasons, "；")
		}
	}
	if blocked {
		rep.Status = "blocked"
		rep.Blocked = true
		rep.BlockReason = blockReason
	} else if len(rep.Errors) > 0 || rep.BackupSkipped != "" {
		rep.Status = "warning"
	} else {
		rep.Status = "ok"
	}
	rep.TotalBytesAfter = usageAfter.Total
	rep.DBBytesAfter = usageAfter.DB
	total, favs, _ := s.CountRepos()
	rep.ReposRemaining = total
	rep.Favorites = favs

	if b, err := json.Marshal(rep); err == nil {
		_ = s.SetSetting("last_maintenance", string(b))
		_ = s.SetSetting("last_maintenance_at", now)
	}
	if err := s.setStorageBlocked(blocked, blockReason, now); err != nil {
		return rep, err
	}
	return rep, nil
}

// RefreshStorageGuard recomputes the persisted write guard from current usage/count.
// It is called on startup so an existing over-budget data directory is visible and
// blocked before new writes arrive.
func (s *Store) RefreshStorageGuard(dataDir string, maxRepos int, budget int64) error {
	if maxRepos <= 0 {
		maxRepos = DefaultMaxRepos
	}
	if budget <= 0 {
		budget = DefaultTotalBudgetBytes
	}
	if strings.TrimSpace(dataDir) == "" {
		dataDir = filepath.Dir(s.path)
	}
	usage, err := s.DataUsage(dataDir)
	if err != nil {
		return err
	}
	total, favs, err := s.CountRepos()
	if err != nil {
		return err
	}
	blocked := false
	var reasons []string
	if usage.Total > budget {
		blocked = true
		reasons = append(reasons, fmt.Sprintf("应用数据总量 %d 字节超过总预算 %d 字节", usage.Total, budget))
	}
	if total > int64(maxRepos) {
		blocked = true
		reasons = append(reasons, fmt.Sprintf("仓库数量 %d 超过上限 %d（收藏 %d 条）", total, maxRepos, favs))
	}
	return s.setStorageBlocked(blocked, strings.Join(reasons, "；"), nowRFC3339())
}

// StorageStatus returns the UI/API view of storage usage and persisted guard state.
func (s *Store) StorageStatus(dataDir string, maxRepos int, budget, softLimit int64) (model.StorageStatus, error) {
	if maxRepos <= 0 {
		maxRepos = DefaultMaxRepos
	}
	if budget <= 0 {
		budget = DefaultTotalBudgetBytes
	}
	if softLimit <= 0 {
		softLimit = DefaultDBSoftLimitBytes
	}
	usage, err := s.DataUsage(dataDir)
	if err != nil {
		return model.StorageStatus{}, err
	}
	blocked, reason, err := s.StorageBlocked()
	if err != nil {
		return model.StorageStatus{}, err
	}
	st := model.StorageStatus{
		TotalBytes: usage.Total, BudgetBytes: budget, DBBytes: usage.DB, DBMainBytes: usage.DBMain,
		BackupsBytes: usage.Backups, LogsBytes: usage.Logs, OtherBytes: usage.Other,
		DBSoftLimit: softLimit, MaxRepos: maxRepos, Blocked: blocked, BlockReason: reason,
	}
	if raw, err := s.GetSetting("last_maintenance"); err == nil && raw != "" {
		var rep model.MaintenanceReport
		if json.Unmarshal([]byte(raw), &rep) == nil {
			st.LastMaintenance = &rep
		}
	}
	return st, nil
}