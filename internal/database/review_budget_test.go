package database

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"openatlas/internal/model"
)

func rawRepo(id int64, fullName, desc, license string, stars int64, fork bool) model.RawRepo {
	owner, name, _ := model.SplitFullName(fullName)
	return model.RawRepo{
		ID: id, FullName: fullName, Owner: owner, Name: name, Description: desc,
		HTMLURL: "https://github.com/" + fullName, Language: "Go", Topics: []string{"automation"},
		License: license, Stars: stars, IsFork: fork,
		GitHubUpdated: "2026-12-20T00:00:00Z", GitHubPushed: "2026-12-20T00:00:00Z",
	}
}

func TestLicenseAndForkFiltersAndFacets(t *testing.T) {
	s := newTestStore(t)
	raws := []model.RawRepo{
		rawRepo(1, "acme/mit", "mit project", "MIT", 100, false),
		rawRepo(2, "acme/apache", "apache project", "Apache-2.0", 90, false),
		rawRepo(3, "acme/other-lic", "other license project", "Other", 80, false),
		rawRepo(4, "acme/no-lic", "no license project", "", 70, false),
		rawRepo(5, "acme/mit-fork", "mit fork project", "MIT", 60, true),
		rawRepo(6, "acme/noassert", "noassert license", "NOASSERTION", 50, false),
	}
	if _, _, err := s.UpsertRepos(raws); err != nil {
		t.Fatal(err)
	}
	// License normalization: NOASSERTION becomes unknown (""), Other is preserved explicitly.
	r6, err := s.GetRepo(6)
	if err != nil || r6.License != "" {
		t.Fatalf("NOASSERTION license = %q err=%v, want empty", r6.License, err)
	}
	facets, err := s.LicenseFacets()
	if err != nil {
		t.Fatal(err)
	}
	if len(facets) < 4 || facets[0].Value != "unknown" || facets[1].Value != "other" {
		t.Fatalf("license facets order wrong: %+v", facets)
	}
	byVal := map[string]int64{}
	for _, f := range facets {
		byVal[f.Value] = f.Count
	}
	if byVal["unknown"] != 2 || byVal["other"] != 1 || byVal["MIT"] != 2 || byVal["Apache-2.0"] != 1 {
		t.Fatalf("license facet counts wrong: %+v", byVal)
	}

	// Default fork=exclude hides fork; include/only behave as documented.
	base := model.ListQuery{Page: 1, PageSize: 50, Archived: "exclude", Sort: "stars"}
	res, err := s.ListRepos(base)
	if err != nil || res.Total != 5 {
		t.Fatalf("default fork filter total=%d err=%v, want 5", res.Total, err)
	}
	q := base
	q.Fork = "include"
	res, _ = s.ListRepos(q)
	if res.Total != 6 {
		t.Fatalf("fork include total=%d, want 6", res.Total)
	}
	q.Fork = "only"
	res, _ = s.ListRepos(q)
	if res.Total != 1 || res.Items[0].ID != 5 {
		t.Fatalf("fork only total=%d items=%+v", res.Total, res.Items)
	}
	// License filters: unknown, other, and case-insensitive SPDX.
	q = base
	q.License = "unknown"
	res, _ = s.ListRepos(q)
	if res.Total != 2 {
		t.Fatalf("license unknown total=%d, want 2", res.Total)
	}
	q.License = "other"
	res, _ = s.ListRepos(q)
	if res.Total != 1 || res.Items[0].ID != 3 {
		t.Fatalf("license other total=%d items=%+v", res.Total, res.Items)
	}
	q.License = "mit"
	res, _ = s.ListRepos(q)
	if res.Total != 1 || res.Items[0].ID != 1 {
		t.Fatalf("license mit (case-insensitive) total=%d, want 1 non-fork MIT", res.Total)
	}
}

func TestReviewLifecycleInvalidationAndCandidates(t *testing.T) {
	s := newTestStore(t)
	raws := []model.RawRepo{rawRepo(1, "acme/fav", "favorite repo", "MIT", 10, false), rawRepo(2, "acme/nonfav", "non favorite", "MIT", 20, false)}
	if _, _, err := s.UpsertRepos(raws); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetFavorite(1, true); err != nil {
		t.Fatal(err)
	}
	// All records start unreviewed relative to a future cutoff => eligible.
	favC, staleC, err := s.CountReviewCandidates("2030-01-01T00:00:00Z")
	if err != nil || favC != 1 || staleC != 1 {
		t.Fatalf("candidates fav=%d stale=%d err=%v", favC, staleC, err)
	}
	// MarkRepoInvalid: favorite kept+invalidated, non-favorite deleted.
	kept, err := s.MarkRepoInvalid(1, "2026-12-24T00:00:00Z")
	if err != nil || !kept {
		t.Fatalf("favorite invalid kept=%v err=%v", kept, err)
	}
	fav, err := s.GetRepo(1)
	if err != nil || fav.InvalidatedAt == "" || !fav.IsFavorite {
		t.Fatalf("invalidated favorite=%+v err=%v", fav, err)
	}
	kept, err = s.MarkRepoInvalid(2, "2026-12-24T00:00:00Z")
	if err != nil || kept {
		t.Fatalf("non-favorite invalid kept=%v err=%v", kept, err)
	}
	if _, err := s.GetRepo(2); !errors.Is(err, ErrNotFound) {
		t.Fatalf("non-favorite invalid should be deleted, err=%v", err)
	}
	// Invalidated favorite is excluded from further review candidates.
	favC, staleC, _ = s.CountReviewCandidates("2030-01-01T00:00:00Z")
	if favC != 0 || staleC != 0 {
		t.Fatalf("invalidated favorite still eligible fav=%d stale=%d", favC, staleC)
	}
	// Re-appearing upstream clears invalidation and refreshes last_reviewed_at.
	reappeared := rawRepo(1, "acme/fav", "favorite repo back", "MIT", 15, false)
	reappeared.FetchedAt = "2026-12-25T00:00:00Z"
	if _, _, err := s.UpsertRepos([]model.RawRepo{reappeared}); err != nil {
		t.Fatal(err)
	}
	fav, _ = s.GetRepo(1)
	if fav.InvalidatedAt != "" || fav.LastReviewedAt != "2026-12-25T00:00:00Z" || !fav.IsFavorite {
		t.Fatalf("reappeared favorite=%+v", fav)
	}
	// MarkRepoReviewAttempt prevents starvation after transient errors without deleting.
	if err := s.MarkRepoReviewAttempt(1, "2030-01-01T01:00:00Z"); err != nil {
		t.Fatal(err)
	}
	cands, err := s.ListReviewCandidates("2030-01-01T00:30:00Z", true, 10)
	if err != nil || len(cands) != 0 {
		t.Fatalf("attempt timestamp did not move candidate: %+v err=%v", cands, err)
	}
	has, err := s.HasEligibleReview("2030-01-01T00:30:00Z")
	if err != nil || has {
		t.Fatalf("HasEligibleReview=%v err=%v", has, err)
	}
}

func TestTrimProtectedCapErrorAndFavorites(t *testing.T) {
	s := newTestStore(t)
	var raws []model.RawRepo
	for i := 1; i <= 60; i++ {
		raws = append(raws, rawRepo(int64(i), fmt.Sprintf("bulk/r-%02d", i), "bulk synthetic repo", "MIT", int64(i), false))
	}
	if _, _, err := s.UpsertRepos(raws); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{1, 2} {
		if _, err := s.SetFavorite(id, true); err != nil {
			t.Fatal(err)
		}
	}
	// Small cap: effective category keep becomes 0, favorites still cannot be removed.
	if removed, err := s.TrimToMaxReposProtected(2, DefaultCategoryKeep); err != nil || removed != 58 {
		t.Fatalf("trim to 2 removed=%d err=%v", removed, err)
	}
	total, favs, _ := s.CountRepos()
	if total != 2 || favs != 2 {
		t.Fatalf("after trim total=%d favs=%d", total, favs)
	}
	// Cap below favorite count must return an explicit ErrRepoCapExceeded.
	_, err := s.TrimToMaxReposProtected(1, DefaultCategoryKeep)
	var capErr *ErrRepoCapExceeded
	if !errors.As(err, &capErr) || capErr.Favorites != 2 || capErr.Max != 1 || capErr.Reason == "" {
		t.Fatalf("cap error=%v", err)
	}
	if total, _, _ = s.CountRepos(); total != 2 {
		t.Fatalf("favorites removed on failed cap: total=%d", total)
	}
}

func TestMaintainBudgetGuardAndBackupOrder(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "openatlas.db")
	backupDir := filepath.Join(dir, "backups")
	s, err := Open(dbPath, backupDir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var raws []model.RawRepo
	for i := 1; i <= 160; i++ {
		raws = append(raws, rawRepo(int64(1000+i), fmt.Sprintf("budget/repo-%03d", i), strings.Repeat("synthetic description ", 4)+fmt.Sprint(i), "MIT", int64(i), false))
	}
	if _, _, err := s.UpsertRepos(raws); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetFavorite(1001, true); err != nil {
		t.Fatal(err)
	}
	// First snapshot.
	if _, err := s.Backup(backupDir, 3); err != nil {
		t.Fatal(err)
	}
	usageBefore, err := s.DataUsage(dir)
	if err != nil || usageBefore.Backups == 0 || usageBefore.Total <= usageBefore.DB {
		t.Fatalf("usage before=%+v err=%v", usageBefore, err)
	}
	// Budget between the current total (with one backup) and DB alone forces cleanup,
	// keeping the favorite and respecting the cap; report must be honest either way.
	budget := usageBefore.Total * 55 / 100
	rep, err := s.Maintain(MaintainOptions{
		DataDir: dir, MaxRepos: 25000, TotalBudget: budget, DBSoftLimit: budget, BackupDir: backupDir,
		BackupKeep: 2, SyncKeep: 5, MinCategoryKeep: DefaultCategoryKeep, RunBackup: true, RunOptimize: true,
	})
	if err != nil {
		t.Fatalf("Maintain: %v", err)
	}
	if rep.TotalBytesBefore <= 0 || rep.TotalBytesAfter <= 0 || rep.ReposRemaining < 1 {
		t.Fatalf("report missing sizes: %+v", rep)
	}
	if _, err := s.GetRepo(1001); err != nil {
		t.Fatalf("favorite removed by budget maintenance: %v", err)
	}
	if rep.Status == "ok" && rep.TotalBytesAfter > budget {
		t.Fatalf("ok maintenance reported over budget: %d > %d", rep.TotalBytesAfter, budget)
	}
	if rep.Status == "blocked" && rep.BlockReason == "" {
		t.Fatalf("blocked without reason: %+v", rep)
	}
	if rep.ReposRemaining == 160 && rep.Status == "ok" {
		t.Fatalf("expected trimming under reduced budget, report=%+v", rep)
	}
	// Backups produced must all be valid and never exceed keep.
	entries, _ := os.ReadDir(backupDir)
	valid := 0
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "openatlas-") && strings.HasSuffix(e.Name(), ".db") {
			if err := verifySQLiteFile(filepath.Join(backupDir, e.Name())); err != nil {
				t.Fatalf("invalid backup %s: %v", e.Name(), err)
			}
			valid++
		}
	}
	if valid > 2 {
		t.Fatalf("backups kept=%d > keep 2", valid)
	}

	// Non-DB files alone exceeding the budget must block writes with an explicit reason,
	// and must NOT delete the last valid backup.
	bigLog := filepath.Join(dir, "logs", "big.log")
	if err := os.MkdirAll(filepath.Dir(bigLog), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bigLog, make([]byte, 256*1024), 0o644); err != nil {
		t.Fatal(err)
	}
	tight := int64(128 * 1024)
	rep2, err := s.Maintain(MaintainOptions{
		DataDir: dir, MaxRepos: 25000, TotalBudget: tight, DBSoftLimit: tight, BackupDir: backupDir,
		BackupKeep: 2, SyncKeep: 5, RunBackup: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if rep2.Status != "blocked" || !rep2.Blocked || rep2.BlockReason == "" {
		t.Fatalf("expected blocked report, got %+v", rep2)
	}
	if rep2.BackupFile != "" || rep2.BackupSkipped == "" {
		t.Fatalf("blocked maintenance must skip new backup honestly: %+v", rep2)
	}
	if len(listBackupFiles(backupDir)) < 1 {
		t.Fatalf("last valid backup was deleted while blocked")
	}
	blocked, reason, err := s.StorageBlocked()
	if err != nil || !blocked || reason == "" {
		t.Fatalf("storage guard not persisted: blocked=%v reason=%q err=%v", blocked, reason, err)
	}
	// Favorite write is refused while blocked; un-favoriting remains possible.
	if _, err := s.SetFavorite(1002, true); !errors.Is(err, ErrStorageBlocked) {
		t.Fatalf("SetFavorite while blocked err=%v, want ErrStorageBlocked", err)
	}
	if _, err := s.SetFavorite(1001, false); err != nil {
		t.Fatalf("unfavorite while blocked must be allowed: %v", err)
	}
	// Startup guard detects over-budget state too.
	if err := s.RefreshStorageGuard(dir, 25000, tight); err != nil {
		t.Fatal(err)
	}
	if blocked, _, _ := s.StorageBlocked(); !blocked {
		t.Fatalf("RefreshStorageGuard did not block over-budget dir")
	}
	// Removing the offending external file and running maintenance clears the guard.
	_ = os.Remove(bigLog)
	rep3, err := s.Maintain(MaintainOptions{
		DataDir: dir, MaxRepos: 25000, TotalBudget: usageBefore.Total * 2, DBSoftLimit: usageBefore.Total * 2, BackupDir: backupDir,
		BackupKeep: 2, SyncKeep: 5, RunBackup: true,
	})
	if err != nil || rep3.Blocked {
		t.Fatalf("recovery maintenance blocked=%v err=%v rep=%+v", rep3.Blocked, err, rep3)
	}
	if blocked, _, _ := s.StorageBlocked(); blocked {
		t.Fatalf("guard still blocked after successful maintenance")
	}
	// Any remaining favorite write must now succeed.
	res, err := s.ListRepos(model.ListQuery{Page: 1, PageSize: 1, Archived: "exclude", Sort: "stars"})
	if err != nil || len(res.Items) == 0 {
		t.Fatalf("list after unblock: %v err=%v", res, err)
	}
	if _, err := s.SetFavorite(res.Items[0].ID, true); err != nil {
		t.Fatalf("SetFavorite after unblock: %v", err)
	}
}

func TestMigrationV1ToV2ReclassifiesAndBacksUp(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "legacy.db")
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(dbPath))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE schema_migrations(version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(schemaV1); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO schema_migrations(version, applied_at) VALUES (1, '2026-12-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO repos(id, full_name, owner, name, description, html_url, language, topics_json, category, resource_type, stars, license, is_favorite, favorite_at, fetched_at, created_at, updated_at, search_text)
		VALUES (77, 'ros/stack', 'ros', 'stack', 'ROS 2 robot navigation and SLAM stack', 'https://github.com/ros/stack', 'C++', '["ros2","robotics","slam"]', 'ai', 'project', 500, 'NOASSERTION', 1, '2026-12-02T00:00:00Z', '2026-12-05T00:00:00Z', '2026-12-05T00:00:00Z', '2026-12-05T00:00:00Z', 'old search text')`); err != nil {
		t.Fatal(err)
	}
	db.Close()

	backupDir := filepath.Join(dir, "backups")
	s, err := Open(dbPath, backupDir)
	if err != nil {
		t.Fatalf("Open v1 db: %v", err)
	}
	defer s.Close()
	var version int
	_ = s.db.QueryRow(`SELECT MAX(version) FROM schema_migrations`).Scan(&version)
	if version != CurrentSchemaVersion {
		t.Fatalf("schema version=%d, want %d", version, CurrentSchemaVersion)
	}
	repo, err := s.GetRepo(77)
	if err != nil {
		t.Fatal(err)
	}
	if repo.Category != "robotics" || repo.License != "" || repo.LastReviewedAt != "2026-12-05T00:00:00Z" || !repo.IsFavorite || repo.FavoriteAt == "" {
		t.Fatalf("migrated repo=%+v", repo)
	}
	entries, _ := os.ReadDir(backupDir)
	found := false
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "pre-migrate-v1-") {
			found = true
		}
	}
	if !found {
		t.Fatalf("pre-migration backup missing in %s", backupDir)
	}
	// Old favorite survives migration and is searchable through the new synonym text.
	res, err := s.ListRepos(model.ListQuery{Q: "机器人", Page: 1, PageSize: 10, Archived: "exclude", Sort: "relevance"})
	if err != nil || res.Total == 0 {
		t.Fatalf("migrated search_text not rebuilt: total=%d err=%v", res.Total, err)
	}
}

func TestDataUsageClassifiesAllFiles(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(filepath.Join(dir, "openatlas.db"), filepath.Join(dir, "backups"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	write := func(rel string, n int) {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, make([]byte, n), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("backups/openatlas-20260101-000000.000.db", 1000)
	write("logs/openatlas.log", 500)
	write("other.tmp", 300)
	u, err := s.DataUsage(dir)
	if err != nil {
		t.Fatal(err)
	}
	if u.Backups != 1000 || u.Logs != 500 || u.Other < 300 || u.DB <= 0 || u.Total < u.DB+u.Backups+u.Logs+u.Other {
		t.Fatalf("usage=%+v", u)
	}
}