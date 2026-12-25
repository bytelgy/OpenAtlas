package database

import (
	"database/sql"
	"errors"
	"fmt"
	"time"

	"openatlas/internal/model"
)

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

// SyncFinish carries the full final counters of a sync run, including query failures,
// incomplete search responses, bounded review results and the maintenance report.
type SyncFinish struct {
	Status            string
	ErrorMessage      string
	NextRetryAt       string
	FinishedAt        time.Time
	QueriesDone       int
	QueriesFailed     int
	QueriesIncomplete int
	Requests          int
	ReposSeen         int
	ReposUpserted     int
	ReposNew          int
	ReviewChecked     int
	ReviewInvalidated int
	ReviewDeferred    int
	MaintenanceJSON   string
}

// FinishSyncRun marks a run finished with final counters (legacy helper).
func (s *Store) FinishSyncRun(id int64, status, errorMessage, nextRetryAt string, finishedAt time.Time, queriesDone, requests, seen, upserted, created int) error {
	return s.FinishSyncRunFull(id, SyncFinish{
		Status: status, ErrorMessage: errorMessage, NextRetryAt: nextRetryAt, FinishedAt: finishedAt,
		QueriesDone: queriesDone, Requests: requests, ReposSeen: seen, ReposUpserted: upserted, ReposNew: created,
	})
}

// FinishSyncRunFull writes all final counters of a sync run in one UPDATE.
func (s *Store) FinishSyncRunFull(id int64, f SyncFinish) error {
	_, err := s.db.Exec(`UPDATE sync_runs SET status=?, error_message=?, next_retry_at=?, finished_at=?, queries_done=?,
		queries_failed=?, queries_incomplete=?, requests=?, repos_seen=?, repos_upserted=?, repos_new=?,
		review_checked=?, review_invalidated=?, review_deferred=?, maintenance_json=? WHERE id=?`,
		f.Status, f.ErrorMessage, f.NextRetryAt, f.FinishedAt.UTC().Format(time.RFC3339), f.QueriesDone,
		f.QueriesFailed, f.QueriesIncomplete, f.Requests, f.ReposSeen, f.ReposUpserted, f.ReposNew,
		f.ReviewChecked, f.ReviewInvalidated, f.ReviewDeferred, f.MaintenanceJSON, id)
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

const syncRunColumns = `id, started_at, finished_at, status, trigger, queries_total, queries_done,
	queries_failed, queries_incomplete, requests, repos_seen, repos_upserted, repos_new,
	review_checked, review_invalidated, review_deferred, error_message, COALESCE(next_retry_at,''),
	COALESCE(maintenance_json,'')`

type rowScanner interface {
	Scan(dest ...any) error
}

func scanSyncRun(sc rowScanner) (*model.SyncRun, error) {
	var r model.SyncRun
	err := sc.Scan(&r.ID, &r.StartedAt, &r.FinishedAt, &r.Status, &r.Trigger, &r.QueriesTotal, &r.QueriesDone,
		&r.QueriesFailed, &r.QueriesIncomplete, &r.Requests, &r.ReposSeen, &r.ReposUpserted, &r.ReposNew,
		&r.ReviewChecked, &r.ReviewInvalidated, &r.ReviewDeferred, &r.ErrorMessage, &r.NextRetryAt, &r.MaintenanceJSON)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// LastSyncRun returns the most recent sync attempt, or nil if none.
func (s *Store) LastSyncRun() (*model.SyncRun, error) {
	row := s.db.QueryRow(`SELECT ` + syncRunColumns + ` FROM sync_runs ORDER BY id DESC LIMIT 1`)
	r, err := scanSyncRun(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return r, err
}

// GetSyncRun returns one sync run by id, or nil.
func (s *Store) GetSyncRun(id int64) (*model.SyncRun, error) {
	row := s.db.QueryRow(`SELECT `+syncRunColumns+` FROM sync_runs WHERE id = ?`, id)
	r, err := scanSyncRun(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return r, err
}

// LastSuccessSyncRun returns the most recent fully successful run, or nil.
// Partial/incomplete/maintenance-warning runs are deliberately excluded.
func (s *Store) LastSuccessSyncRun() (*model.SyncRun, error) {
	row := s.db.QueryRow(`SELECT ` + syncRunColumns + ` FROM sync_runs WHERE status='success' ORDER BY id DESC LIMIT 1`)
	r, err := scanSyncRun(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return r, err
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

// ReviewCandidate is a repository selected for the bounded existence/metadata re-check.
type ReviewCandidate struct {
	ID             int64
	FullName       string
	IsFavorite     bool
	LastReviewedAt string
}

// ListReviewCandidates returns up to limit records of one bucket whose last existence
// check is older than cutoff (or never recorded), oldest first to prevent starvation.
func (s *Store) ListReviewCandidates(cutoff string, favorites bool, limit int) ([]ReviewCandidate, error) {
	if limit <= 0 {
		return nil, nil
	}
	fav := 0
	if favorites {
		fav = 1
	}
	rows, err := s.db.Query(`SELECT id, full_name, is_favorite, COALESCE(last_reviewed_at,'') FROM repos
		WHERE invalidated_at = '' AND is_favorite = ? AND (COALESCE(last_reviewed_at,'') = '' OR last_reviewed_at < ?)
		ORDER BY CASE WHEN COALESCE(last_reviewed_at,'') = '' THEN 0 ELSE 1 END, last_reviewed_at ASC, id ASC LIMIT ?`, fav, cutoff, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ReviewCandidate
	for rows.Next() {
		var c ReviewCandidate
		var f int
		if err := rows.Scan(&c.ID, &c.FullName, &f, &c.LastReviewedAt); err != nil {
			return nil, err
		}
		c.IsFavorite = f == 1
		out = append(out, c)
	}
	return out, rows.Err()
}

// CountReviewCandidates counts eligible records in both buckets for deferred reporting.
func (s *Store) CountReviewCandidates(cutoff string) (favorites, stale int64, err error) {
	err = s.db.QueryRow(`SELECT
		COALESCE(SUM(CASE WHEN is_favorite = 1 THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN is_favorite = 0 THEN 1 ELSE 0 END),0)
		FROM repos WHERE invalidated_at = '' AND (COALESCE(last_reviewed_at,'') = '' OR last_reviewed_at < ?)`, cutoff).Scan(&favorites, &stale)
	return
}

// HasEligibleReview reports whether any record still needs a bounded review.
func (s *Store) HasEligibleReview(cutoff string) (bool, error) {
	f, st, err := s.CountReviewCandidates(cutoff)
	if err != nil {
		return false, err
	}
	return f+st > 0, nil
}

// MarkRepoInvalid handles a confirmed 404/410 for a repository: favorites are kept
// and marked invalidated (never silently deleted); non-favorites are removed.
func (s *Store) MarkRepoInvalid(id int64, at string) (keptFavorite bool, err error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	var fav int
	err = s.db.QueryRow(`SELECT is_favorite FROM repos WHERE id = ?`, id).Scan(&fav)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if fav == 1 {
		_, err = s.db.Exec(`UPDATE repos SET invalidated_at = ?, last_reviewed_at = ? WHERE id = ?`, at, at, id)
		return true, err
	}
	_, err = s.db.Exec(`DELETE FROM repos WHERE id = ?`, id)
	return false, err
}

// MarkRepoReviewAttempt records an attempted review that hit a transient error so
// the rotation moves on instead of starving later records; the row is never deleted.
func (s *Store) MarkRepoReviewAttempt(id int64, at string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err := s.db.Exec(`UPDATE repos SET last_reviewed_at = ? WHERE id = ?`, at, id)
	return err
}

// DeleteRepo removes one repository by ID.
func (s *Store) DeleteRepo(id int64) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err := s.db.Exec(`DELETE FROM repos WHERE id = ?`, id)
	return err
}

// Setting helpers -----------------------------------------------------------

func (s *Store) GetSetting(key string) (string, error) {
	var v string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

func (s *Store) SetSetting(key, value string) error {
	_, err := s.db.Exec(`INSERT INTO settings(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

func (s *Store) SetSeedGeneratedAt(at string) error {
	return s.SetSetting("seed_generated_at", at)
}

func (s *Store) SeedGeneratedAt() (string, error) {
	return s.GetSetting("seed_generated_at")
}

// StorageBlocked returns the persisted write guard state.
func (s *Store) StorageBlocked() (bool, string, error) {
	v, err := s.GetSetting("storage_blocked")
	if err != nil {
		return false, "", err
	}
	if v != "1" {
		return false, "", nil
	}
	reason, err := s.GetSetting("storage_block_reason")
	if err != nil {
		return true, "", err
	}
	return true, reason, nil
}

func (s *Store) setStorageBlocked(blocked bool, reason string, at string) error {
	if err := s.SetSetting("storage_blocked", map[bool]string{true: "1", false: "0"}[blocked]); err != nil {
		return err
	}
	if err := s.SetSetting("storage_block_reason", reason); err != nil {
		return err
	}
	if blocked {
		return s.SetSetting("storage_blocked_at", at)
	}
	return s.SetSetting("storage_blocked_at", "")
}

// ReviewError wraps a review failure message for display.
type ReviewError struct {
	ID      int64
	Message string
}

func (e ReviewError) Error() string { return fmt.Sprintf("repo %d: %s", e.ID, e.Message) }