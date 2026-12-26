package database

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"openatlas/internal/model"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	dir := t.TempDir()
	s, err := Open(filepath.Join(dir, "test.db"), filepath.Join(dir, "backups"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func sampleRaw() []model.RawRepo {
	return []model.RawRepo{
		{ID: 1, FullName: "acme/vision-kit", Owner: "acme", Name: "vision-kit", Description: "机器视觉工具箱，支持图像检测", HTMLURL: "https://github.com/acme/vision-kit", Language: "Go", Topics: []string{"computer-vision", "go"}, Stars: 5000, Forks: 100, License: "MIT", GitHubCreated: "2023-01-01T00:00:00Z", GitHubUpdated: "2026-12-20T00:00:00Z", GitHubPushed: "2026-12-20T00:00:00Z"},
		{ID: 2, FullName: "acme/mcp-server-db", Owner: "acme", Name: "mcp-server-db", Description: "MCP server for SQL databases", HTMLURL: "https://github.com/acme/mcp-server-db", Language: "TypeScript", Topics: []string{"mcp", "database"}, Stars: 1200, Forks: 30, License: "Apache-2.0", GitHubUpdated: "2026-12-23T00:00:00Z", GitHubPushed: "2026-12-23T00:00:00Z"},
		{ID: 3, FullName: "acme/react-ui", Owner: "acme", Name: "react-ui", Description: "React component library", HTMLURL: "https://github.com/acme/react-ui", Language: "TypeScript", Topics: []string{"react", "frontend"}, Stars: 8000, Forks: 500, License: "MIT", GitHubUpdated: "2026-06-01T00:00:00Z", GitHubPushed: "2026-06-01T00:00:00Z"},
		{ID: 4, FullName: "acme/old-archived", Owner: "acme", Name: "old-archived", Description: "Archived command line tool", HTMLURL: "https://github.com/acme/old-archived", Language: "Go", Topics: []string{"cli"}, Stars: 15000, Archived: true, GitHubUpdated: "2020-01-01T00:00:00Z", GitHubPushed: "2020-01-01T00:00:00Z"},
		{ID: 5, FullName: "acme/claude-skills", Owner: "acme", Name: "claude-skills", Description: "Claude skills for document workflows", HTMLURL: "https://github.com/acme/claude-skills", Language: "Python", Topics: []string{"claude-skills"}, Stars: 300, GitHubUpdated: "2026-12-10T00:00:00Z", GitHubPushed: "2026-12-10T00:00:00Z"},
		{ID: 6, FullName: "acme/kubernetes-ops", Owner: "acme", Name: "kubernetes-ops", Description: "Kubernetes operator and deployment tools", HTMLURL: "https://github.com/acme/kubernetes-ops", Language: "Go", Topics: []string{"kubernetes", "devops"}, Stars: 2200, GitHubUpdated: "2026-12-22T00:00:00Z", GitHubPushed: "2026-12-22T00:00:00Z"},
		{ID: 7, FullName: "acme/prompt-pack", Owner: "acme", Name: "prompt-pack", Description: "Curated prompt collection for developers", HTMLURL: "https://github.com/acme/prompt-pack", Language: "Markdown", Topics: []string{"prompts"}, Stars: 90, GitHubUpdated: "2026-11-01T00:00:00Z", GitHubPushed: "2026-11-01T00:00:00Z"},
		{ID: 8, FullName: "acme/agent-lab", Owner: "acme", Name: "agent-lab", Description: "Autonomous AI agent framework", HTMLURL: "https://github.com/acme/agent-lab", Language: "Python", Topics: []string{"ai-agent"}, Stars: 4300, GitHubUpdated: "2026-12-18T00:00:00Z", GitHubPushed: "2026-12-18T00:00:00Z"},
		{ID: 9, FullName: "acme/password-manager", Owner: "acme", Name: "password-manager", Description: "开源密码管理器与隐私工具", HTMLURL: "https://github.com/acme/password-manager", Language: "Rust", Topics: []string{"security", "privacy"}, Stars: 700, GitHubUpdated: "2026-12-15T00:00:00Z", GitHubPushed: "2026-12-15T00:00:00Z"},
		{ID: 10, FullName: "acme/data-pipeline", Owner: "acme", Name: "data-pipeline", Description: "ETL data pipeline for analytics", HTMLURL: "https://github.com/acme/data-pipeline", Language: "Python", Topics: []string{"etl", "data-engineering"}, Stars: 400, GitHubUpdated: "2026-12-19T00:00:00Z", GitHubPushed: "2026-12-19T00:00:00Z"},
		{ID: 11, FullName: "acme/react-native-app", Owner: "acme", Name: "react-native-app", Description: "Mobile app with React Native", HTMLURL: "https://github.com/acme/react-native-app", Language: "TypeScript", Topics: []string{"react-native", "android"}, Stars: 600, GitHubUpdated: "2026-12-21T00:00:00Z", GitHubPushed: "2026-12-21T00:00:00Z"},
		{ID: 12, FullName: "acme/plugin-tool", Owner: "acme", Name: "plugin-tool", Description: "Plugin for editors", HTMLURL: "https://github.com/acme/plugin-tool", Language: "JavaScript", Topics: []string{"plugin"}, Stars: 50, GitHubUpdated: "2026-01-01T00:00:00Z", GitHubPushed: "2026-01-01T00:00:00Z"},
	}
}

func seedSample(t *testing.T, s *Store) {
	t.Helper()
	upserted, created, err := s.UpsertRepos(sampleRaw())
	if err != nil {
		t.Fatalf("UpsertRepos: %v", err)
	}
	if upserted != 12 || created != 12 {
		t.Fatalf("upserted=%d created=%d, want 12/12", upserted, created)
	}
}

func TestOpenMigrateAndIntegrity(t *testing.T) {
	s := newTestStore(t)
	var version int
	if err := s.db.QueryRow(`SELECT MAX(version) FROM schema_migrations`).Scan(&version); err != nil {
		t.Fatalf("schema_migrations: %v", err)
	}
	if version != CurrentSchemaVersion {
		t.Fatalf("schema version = %d, want %d", version, CurrentSchemaVersion)
	}
	var idxCount int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name IN (
		'idx_repos_default_stars','idx_repos_default_category_stars','idx_repos_default_fav_stars',
		'idx_repos_default_pushed','idx_repos_default_search_rank')`).Scan(&idxCount); err != nil || idxCount != 5 {
		t.Fatalf("schema v3 partial indexes = %d err=%v, want 5", idxCount, err)
	}
	ic, err := s.IntegrityCheck()
	if err != nil || ic != "ok" {
		t.Fatalf("integrity = %q err=%v", ic, err)
	}
	var mode string
	if err := s.db.QueryRow(`PRAGMA journal_mode`).Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("journal_mode = %q err=%v, want wal", mode, err)
	}
}

func TestUpsertValidationAndFTS(t *testing.T) {
	s := newTestStore(t)
	bad := []model.RawRepo{
		{ID: 100, FullName: "evil/xss", HTMLURL: "javascript:alert(1)", Name: "xss"},
		{ID: 101, FullName: "evil/http", HTMLURL: "http://github.com/evil/http", Name: "http"},
		{ID: 102, FullName: "evil/other", HTMLURL: "https://evil.com/a/b", Name: "other"},
		{ID: 103, FullName: "evil/query", HTMLURL: "https://github.com/a/b?x=1", Name: "query"},
		{ID: 0, FullName: "no/id", HTMLURL: "https://github.com/a/b"},
	}
	u, c, err := s.UpsertRepos(bad)
	if err != nil || u != 0 || c != 0 {
		t.Fatalf("invalid repos should be skipped: u=%d c=%d err=%v", u, c, err)
	}
	seedSample(t, s)
	stale, err := s.FTSStaleCount()
	if err != nil || stale != 0 {
		t.Fatalf("stale=%d err=%v, want 0", stale, err)
	}
	// Search via trigram index (>=3 runes per word).
	res, err := s.ListRepos(model.ListQuery{Q: "机器视觉", Page: 1, PageSize: 24, Archived: "exclude", Sort: "relevance"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 1 || res.Items[0].ID != 1 {
		t.Fatalf("FTS Chinese query got %d items, want repo 1", len(res.Items))
	}
	// 2-rune word: trigram cannot index it, must fall back to LIKE.
	// ("机器" is intentionally broad now because AI records index the synonym 机器学习.)
	res, err = s.ListRepos(model.ListQuery{Q: "视觉", Page: 1, PageSize: 24, Archived: "exclude", Sort: "relevance"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 1 || res.Items[0].ID != 1 {
		t.Fatalf("short Chinese LIKE query got %d items, want repo 1", len(res.Items))
	}
	// The fast short-query path must report the exact total and handle out-of-range pages.
	res, err = s.ListRepos(model.ListQuery{Q: "视觉", Page: 1, PageSize: 24, Archived: "exclude", Sort: "relevance"})
	if err != nil || res.Total != 1 || res.TotalPages != 1 {
		t.Fatalf("short Chinese total: total=%d pages=%d err=%v, want 1/1", res.Total, res.TotalPages, err)
	}
	res, err = s.ListRepos(model.ListQuery{Q: "视觉", Page: 2, PageSize: 1, Archived: "exclude", Sort: "relevance"})
	if err != nil || res.Total != 1 || len(res.Items) != 0 {
		t.Fatalf("short Chinese out-of-range page: total=%d items=%d err=%v", res.Total, len(res.Items), err)
	}
	res, err = s.ListRepos(model.ListQuery{Q: "绝不存在词", Page: 1, PageSize: 1, Archived: "exclude", Sort: "relevance"})
	if err != nil || res.Total != 0 || len(res.Items) != 0 {
		t.Fatalf("short Chinese zero-match query: total=%d items=%d err=%v", res.Total, len(res.Items), err)
	}
	// Category synonym search: Chinese "机器人" finds robotics records via indexed labels,
	// and "数据库" matches both description and the data-category synonym labels.
	res, err = s.ListRepos(model.ListQuery{Q: "数据库", Page: 1, PageSize: 24, Archived: "exclude", Sort: "relevance"})
	if err != nil || len(res.Items) == 0 {
		t.Fatalf("synonym Chinese query got %d items err=%v", len(res.Items), err)
	}
	// Multi-word FTS AND.
	res, err = s.ListRepos(model.ListQuery{Q: "MCP database", Page: 1, PageSize: 24, Archived: "exclude", Sort: "relevance"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 1 || res.Items[0].ID != 2 {
		t.Fatalf("MCP database got %d items, want repo 2", len(res.Items))
	}
	// LIKE wildcard injection must not match everything.
	res, err = s.ListRepos(model.ListQuery{Q: "100%", Page: 1, PageSize: 24, Archived: "exclude", Sort: "relevance"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Total != 0 {
		t.Fatalf("query \"100%%\" matched %d items, wildcard was not escaped", res.Total)
	}
	if !UsesFTS("机器视觉") || UsesFTS("机器") || UsesFTS("mcp db") || UsesFTS("") {
		t.Fatalf("UsesFTS routing mismatch")
	}
	if got := BuildFTSQuery("MCP database"); got != `"mcp" "database"` {
		t.Fatalf("BuildFTSQuery = %q", got)
	}
	// Update must trigger FTS refresh.
	raw := sampleRaw()
	raw[0].Description = "全新的描述包含量子计算关键词"
	if _, _, err := s.UpsertRepos(raw[:1]); err != nil {
		t.Fatal(err)
	}
	stale, _ = s.FTSStaleCount()
	if stale != 0 {
		t.Fatalf("stale=%d after update, want 0", stale)
	}
	res, err = s.ListRepos(model.ListQuery{Q: "量子计算", Page: 1, PageSize: 24, Archived: "exclude", Sort: "relevance"})
	if err != nil || len(res.Items) != 1 || res.Items[0].ID != 1 {
		t.Fatalf("updated description not searchable: len=%d err=%v", len(res.Items), err)
	}
	res, _ = s.ListRepos(model.ListQuery{Q: "机器视觉", Page: 1, PageSize: 24, Archived: "exclude", Sort: "relevance"})
	if len(res.Items) != 0 {
		t.Fatalf("old description still present in FTS")
	}
}

func TestListFiltersSortPagination(t *testing.T) {
	s := newTestStore(t)
	seedSample(t, s)

	all, err := s.ListRepos(model.ListQuery{Page: 1, PageSize: 100, Archived: "exclude", Sort: "stars"})
	if err != nil {
		t.Fatal(err)
	}
	if all.Total != 11 || len(all.Items) != 11 {
		t.Fatalf("default total=%d items=%d, want 11 (archived excluded)", all.Total, len(all.Items))
	}
	if all.Items[0].ID != 3 || all.Items[0].Stars != 8000 {
		t.Fatalf("stars sort first = %d (%d stars), want repo 3", all.Items[0].ID, all.Items[0].Stars)
	}
	for _, it := range all.Items {
		if it.Archived {
			t.Fatalf("archived repo leaked into default listing")
		}
	}
	if all.Items[0].CategoryLabel == "" || all.Items[0].ResourceLabel == "" {
		t.Fatalf("labels missing")
	}
	if all.TotalPages != 1 {
		t.Fatalf("total_pages=%d, want 1", all.TotalPages)
	}

	inc, _ := s.ListRepos(model.ListQuery{Page: 1, PageSize: 100, Archived: "include", Sort: "stars"})
	if inc.Total != 12 || inc.Items[0].ID != 4 {
		t.Fatalf("include archived total=%d first=%d", inc.Total, inc.Items[0].ID)
	}
	only, _ := s.ListRepos(model.ListQuery{Page: 1, PageSize: 100, Archived: "only", Sort: "stars"})
	if only.Total != 1 || only.Items[0].ID != 4 {
		t.Fatalf("only archived total=%d", only.Total)
	}

	// category / resource / language / min_stars / updated_days
	infra, _ := s.ListRepos(model.ListQuery{Category: "infra", Page: 1, PageSize: 24, Archived: "exclude", Sort: "stars"})
	if infra.Total != 1 || infra.Items[0].ID != 6 {
		t.Fatalf("infra filter total=%d", infra.Total)
	}
	mcp, _ := s.ListRepos(model.ListQuery{ResourceType: "mcp", Page: 1, PageSize: 24, Archived: "exclude", Sort: "stars"})
	if mcp.Total != 1 || mcp.Items[0].ID != 2 {
		t.Fatalf("mcp filter total=%d", mcp.Total)
	}
	goLang, _ := s.ListRepos(model.ListQuery{Language: "Go", Page: 1, PageSize: 24, Archived: "exclude", Sort: "stars"})
	if goLang.Total != 2 {
		t.Fatalf("Go language filter total=%d, want 2 (archived Go excluded)", goLang.Total)
	}
	// language match is case-sensitive against stored value per API contract.
	goLower, _ := s.ListRepos(model.ListQuery{Language: "go", Page: 1, PageSize: 24, Archived: "exclude", Sort: "stars"})
	if goLower.Total != 0 {
		t.Fatalf("lowercase go should not match stored 'Go': total=%d", goLower.Total)
	}
	big, _ := s.ListRepos(model.ListQuery{MinStars: 4000, Page: 1, PageSize: 24, Archived: "exclude", Sort: "stars"})
	if big.Total != 3 {
		t.Fatalf("min_stars=4000 total=%d, want 3 (3,1,8)", big.Total)
	}
	recent, _ := s.ListRepos(model.ListQuery{UpdatedDays: 7, Page: 1, PageSize: 24, Archived: "exclude", Sort: "stars"})
	for _, it := range recent.Items {
		tm, err := time.Parse(time.RFC3339, it.GitHubPushed)
		if err != nil || time.Since(tm) > 7*24*time.Hour {
			t.Fatalf("updated_days leaked repo %s pushed %s", it.FullName, it.GitHubPushed)
		}
	}
	if recent.Total == 0 || recent.Total >= 11 {
		t.Fatalf("updated_days=7 total=%d looks wrong", recent.Total)
	}

	pushed, _ := s.ListRepos(model.ListQuery{Page: 1, PageSize: 3, Archived: "exclude", Sort: "pushed"})
	if pushed.Items[0].ID != 2 || pushed.TotalPages != 4 || len(pushed.Items) != 3 {
		t.Fatalf("pushed sort/page: first=%d totalPages=%d len=%d", pushed.Items[0].ID, pushed.TotalPages, len(pushed.Items))
	}
	page4, _ := s.ListRepos(model.ListQuery{Page: 4, PageSize: 3, Archived: "exclude", Sort: "pushed"})
	if len(page4.Items) != 2 {
		t.Fatalf("page 4 len=%d, want 2", len(page4.Items))
	}
	page5, _ := s.ListRepos(model.ListQuery{Page: 5, PageSize: 3, Archived: "exclude", Sort: "pushed"})
	if len(page5.Items) != 0 || page5.Total != 11 {
		t.Fatalf("page beyond total should be empty, got %d", len(page5.Items))
	}
	byName, _ := s.ListRepos(model.ListQuery{Page: 1, PageSize: 100, Archived: "exclude", Sort: "name"})
	if byName.Items[0].FullName != "acme/agent-lab" {
		t.Fatalf("name sort first=%q", byName.Items[0].FullName)
	}
	// Default sort when empty: relevance -> falls back to stars ordering without query.
	def, _ := s.ListRepos(model.ListQuery{Page: 1, PageSize: 24, Archived: "exclude"})
	if def.Items[0].ID != 3 {
		t.Fatalf("default sort first=%d, want repo 3", def.Items[0].ID)
	}
	// Search sort relevance via FTS.
	rel, _ := s.ListRepos(model.ListQuery{Q: "react", Page: 1, PageSize: 24, Archived: "exclude", Sort: "relevance"})
	if rel.Total != 2 {
		t.Fatalf("react hits=%d, want 2", rel.Total)
	}
	// Short-word fallback with two words: "ai" is 2 runes, so the whole query uses LIKE.
	fallback, _ := s.ListRepos(model.ListQuery{Q: "ai agent", Page: 1, PageSize: 24, Archived: "exclude", Sort: "relevance"})
	found := false
	for _, it := range fallback.Items {
		if it.ID == 8 {
			found = true
		}
	}
	if !found {
		t.Fatalf("short-word fallback did not find agent-lab (total=%d)", fallback.Total)
	}
}

func TestFavoritesSurviveUpsertAndCleanup(t *testing.T) {
	s := newTestStore(t)
	seedSample(t, s)
	repo, err := s.SetFavorite(2, true)
	if err != nil || !repo.IsFavorite || repo.FavoriteAt == "" {
		t.Fatalf("SetFavorite: %+v err=%v", repo, err)
	}
	// Upsert must preserve favorite state and timestamp.
	raw := sampleRaw()[1]
	raw.Stars = 1300
	raw.Description = "MCP server for SQL databases (updated)"
	if _, _, err := s.UpsertRepos([]model.RawRepo{raw}); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetRepo(2)
	if !got.IsFavorite || got.FavoriteAt == "" || got.Stars != 1300 {
		t.Fatalf("favorite lost or fields not updated: %+v", got)
	}
	favs, _ := s.ListRepos(model.ListQuery{Favorite: true, Page: 1, PageSize: 24, Archived: "exclude", Sort: "stars"})
	if favs.Total != 1 || favs.Items[0].ID != 2 {
		t.Fatalf("favorite filter total=%d", favs.Total)
	}
	// Prune lowest-star non-favorites, never favorites.
	removed, err := s.PruneNonFavorite(2)
	if err != nil || removed != 2 {
		t.Fatalf("PruneNonFavorite removed=%d err=%v", removed, err)
	}
	if _, err := s.GetRepo(12); err != ErrNotFound {
		t.Fatalf("lowest-star repo 12 should be removed, err=%v", err)
	}
	if _, err := s.GetRepo(7); err != ErrNotFound {
		t.Fatalf("second lowest repo 7 should be removed, err=%v", err)
	}
	if _, err := s.GetRepo(2); err != nil {
		t.Fatalf("favorite was removed: %v", err)
	}
	// TrimToMaxRepos keeps favorites even below the star cutoff.
	trimmed, err := s.TrimToMaxRepos(3)
	if err != nil {
		t.Fatal(err)
	}
	total, favCount, _ := s.CountRepos()
	if total != 3 || favCount != 1 || trimmed != 7 {
		t.Fatalf("after trim total=%d fav=%d trimmed=%d, want 3/1/7", total, favCount, trimmed)
	}
	if _, err := s.GetRepo(2); err != nil {
		t.Fatalf("favorite removed by TrimToMaxRepos: %v", err)
	}
	if _, err := s.GetRepo(3); err != nil {
		t.Fatalf("top non-favorite removed: %v", err)
	}
	stale, _ := s.FTSStaleCount()
	if stale != 0 {
		t.Fatalf("FTS stale=%d after deletions", stale)
	}
	// Unfavorite missing repo -> ErrNotFound.
	if _, err := s.SetFavorite(999999, true); err != ErrNotFound {
		t.Fatalf("favorite missing repo err=%v, want ErrNotFound", err)
	}
}

func TestSoftLimitTrimKeepsFavorites(t *testing.T) {
	s := newTestStore(t)
	var raws []model.RawRepo
	for i := 1; i <= 120; i++ {
		raws = append(raws, model.RawRepo{
			ID: int64(1000 + i), FullName: "bulk/repo-" + itoa(i), Owner: "bulk", Name: "repo-" + itoa(i),
			Description: "synthetic repository for soft limit testing " + itoa(i),
			HTMLURL: "https://github.com/bulk/repo-" + itoa(i), Language: "Go", Stars: int64(i),
			Topics: []string{"automation"}, GitHubPushed: "2026-01-01T00:00:00Z",
		})
	}
	if _, _, err := s.UpsertRepos(raws); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{1001, 1002} {
		if _, err := s.SetFavorite(id, true); err != nil {
			t.Fatal(err)
		}
	}
	before := s.DBFileSize()
	// Protected top-N-per-category records (all rows are in one category) set the floor;
	// ask for 70% of the original size which is reachable after removing the low-star tail.
	removed, vacuumed, err := s.SoftLimitTrim(before * 70 / 100)
	if err != nil {
		t.Fatalf("SoftLimitTrim: %v", err)
	}
	if removed == 0 || !vacuumed {
		t.Fatalf("expected removals and vacuum, removed=%d vacuumed=%v size=%d", removed, vacuumed, before)
	}
	total, favs, _ := s.CountRepos()
	if favs != 2 || total >= 120 {
		t.Fatalf("total=%d favs=%d, want favorites 2 preserved and some removed", total, favs)
	}
	for _, id := range []int64{1001, 1002} {
		if _, err := s.GetRepo(id); err != nil {
			t.Fatalf("favorite %d lost: %v", id, err)
		}
	}
	stale, _ := s.FTSStaleCount()
	if stale != 0 {
		t.Fatalf("FTS stale=%d after vacuum", stale)
	}
	if s.DBFileSize() >= before {
		t.Fatalf("DB size did not shrink: before=%d after=%d", before, s.DBFileSize())
	}
	// An unreachable soft limit (below the preserved-floor footprint) must report an
	// explicit error instead of pretending success, while favorites remain intact.
	if _, _, err := s.SoftLimitTrim(4 * 1024); err == nil {
		t.Fatalf("unreachable soft limit must return ErrRepoCapExceeded")
	}
	_, favs, _ = s.CountRepos()
	if favs != 2 {
		t.Fatalf("favorites lost after failed soft trim: %d", favs)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

func TestBackupRotationAndRestore(t *testing.T) {
	s := newTestStore(t)
	seedSample(t, s)
	dir := filepath.Join(t.TempDir(), "backups")
	for i := 0; i < 4; i++ {
		if _, err := s.Backup(dir, 3); err != nil {
			t.Fatalf("Backup %d: %v", i, err)
		}
		time.Sleep(5 * time.Millisecond)
	}
	entries, _ := os.ReadDir(dir)
	var backups []string
	for _, e := range entries {
		if filepath.Ext(e.Name()) == ".db" {
			backups = append(backups, e.Name())
		}
	}
	if len(backups) != 3 {
		t.Fatalf("backups kept=%d, want 3 (%v)", len(backups), backups)
	}
	// Newest backup must be a valid, complete OpenAtlas database.
	latest := filepath.Join(dir, backups[len(backups)-1])
	restored, err := Open(latest, "")
	if err != nil {
		t.Fatalf("open backup: %v", err)
	}
	defer restored.Close()
	total, _, _ := restored.CountRepos()
	if total != 12 {
		t.Fatalf("backup repo count=%d, want 12", total)
	}
	if ic, err := restored.IntegrityCheck(); err != nil || ic != "ok" {
		t.Fatalf("backup integrity=%q err=%v", ic, err)
	}
}

func TestSyncRunsLifecycleAndPrune(t *testing.T) {
	s := newTestStore(t)
	now := time.Now().UTC()
	for i := 0; i < 55; i++ {
		id, err := s.StartSyncRun("manual", 10, now)
		if err != nil {
			t.Fatal(err)
		}
		_ = s.UpdateSyncRun(id, 5, 5, 500, 500, 10)
		if i == 53 {
			if err := s.FinishSyncRun(id, "success", "", "", now, 10, 10, 1000, 1000, 20); err != nil {
				t.Fatal(err)
			}
		} else if i == 54 {
			// leave running to simulate a crash
		} else {
			_ = s.FinishSyncRun(id, "failed", "boom", now.Add(30*time.Minute).Format(time.RFC3339), now, 0, 1, 0, 0, 0)
		}
	}
	pruned, err := s.PruneSyncRuns(50)
	if err != nil || pruned != 5 {
		t.Fatalf("pruned=%d err=%v, want 5", pruned, err)
	}
	last, err := s.LastSyncRun()
	if err != nil || last == nil || last.Status != "running" {
		t.Fatalf("last run = %+v err=%v", last, err)
	}
	ls, err := s.LastSuccessSyncRun()
	if err != nil || ls == nil {
		t.Fatalf("last success = %+v err=%v", ls, err)
	}
	changed, err := s.MarkStaleSyncRuns(now)
	if err != nil || changed != 1 {
		t.Fatalf("stale marked=%d err=%v, want 1", changed, err)
	}
	last, _ = s.LastSyncRun()
	if last.Status != "failed" || last.ErrorMessage == "" || last.FinishedAt == "" {
		t.Fatalf("stale run not marked failed: %+v", last)
	}
	// Prune with keep=1 leaves only latest.
	n, _ := s.PruneSyncRuns(1)
	if n != 49 {
		t.Fatalf("prune to 1 removed %d, want 49", n)
	}
}

func TestFacetsCounts(t *testing.T) {
	s := newTestStore(t)
	seedSample(t, s)
	cats, rts, langs, err := s.Facets()
	if err != nil {
		t.Fatal(err)
	}
	if len(cats) != 19 || len(rts) != 6 {
		t.Fatalf("facets len cats=%d rts=%d", len(cats), len(rts))
	}
	var sum int64
	var mcpCount int64
	var aiLabel string
	for _, c := range cats {
		sum += c.Count
		if c.Value == "ai" {
			aiLabel = c.Label
		}
	}
	for _, r := range rts {
		if r.Value == "mcp" {
			mcpCount = r.Count
		}
	}
	if sum != 12 || mcpCount < 1 || aiLabel != "AI 与智能体" {
		t.Fatalf("facets sum=%d mcp=%d aiLabel=%q", sum, mcpCount, aiLabel)
	}
	if len(langs) == 0 || langs[0].Count == 0 {
		t.Fatalf("languages empty")
	}
}

func TestResetFTS(t *testing.T) {
	s := newTestStore(t)
	seedSample(t, s)
	if _, err := s.db.Exec(`DELETE FROM repos_fts`); err != nil {
		t.Fatal(err)
	}
	res, _ := s.ListRepos(model.ListQuery{Q: "kubernetes", Page: 1, PageSize: 24, Archived: "exclude", Sort: "relevance"})
	if res.Total != 0 {
		t.Fatalf("FTS should be empty before rebuild")
	}
	if err := s.ResetFTS(); err != nil {
		t.Fatal(err)
	}
	res, _ = s.ListRepos(model.ListQuery{Q: "kubernetes", Page: 1, PageSize: 24, Archived: "exclude", Sort: "relevance"})
	if res.Total != 1 {
		t.Fatalf("after rebuild kubernetes hits=%d, want 1", res.Total)
	}
	stale, _ := s.FTSStaleCount()
	if stale != 0 {
		t.Fatalf("stale=%d", stale)
	}
}

func TestInsertReposBatch(t *testing.T) {
	s := newTestStore(t)
	raws := sampleRaw()
	// Add enough rows to span multiple 30-row chunks, including a duplicate ID,
	// an invalid row and an invalid GitHub URL that must be ignored.
	for i := 0; i < 75; i++ {
		id := int64(1000 + i)
		raws = append(raws, model.RawRepo{
			ID: id, FullName: fmt.Sprintf("batch/repo-%d", i), Owner: "batch", Name: fmt.Sprintf("repo-%d", i),
			Description: "MCP server toolkit for batch insertion testing", HTMLURL: fmt.Sprintf("https://github.com/batch/repo-%d", i),
			Language: "Go", Topics: []string{"mcp", "cli"}, Stars: int64(i), GitHubPushed: "2026-12-20T00:00:00Z",
		})
	}
	raws = append(raws,
		model.RawRepo{ID: 1000, FullName: "batch/duplicate-id", HTMLURL: "https://github.com/batch/duplicate-id", Name: "duplicate-id"},
		model.RawRepo{ID: 0, FullName: "batch/zero-id", HTMLURL: "https://github.com/batch/zero-id", Name: "zero-id"},
		model.RawRepo{ID: 5000, FullName: "batch/bad-url", HTMLURL: "javascript:alert(1)", Name: "bad-url"},
	)
	inserted, skipped, err := s.InsertReposBatch(raws)
	if err != nil {
		t.Fatalf("InsertReposBatch: %v", err)
	}
	if inserted != 87 || skipped != 0 { // 12 + 75 unique valid rows
		t.Fatalf("inserted=%d skipped=%d, want 87/0", inserted, skipped)
	}
	// Mark one favorite, then re-run: nothing inserted, existing favorite preserved.
	if _, err := s.SetFavorite(1003, true); err != nil {
		t.Fatalf("SetFavorite: %v", err)
	}
	inserted2, skipped2, err := s.InsertReposBatch(raws)
	if err != nil {
		t.Fatalf("InsertReposBatch rerun: %v", err)
	}
	if inserted2 != 0 || skipped2 != 87 {
		t.Fatalf("rerun inserted=%d skipped=%d, want 0/87", inserted2, skipped2)
	}
	repo, err := s.GetRepo(1003)
	if err != nil || !repo.IsFavorite {
		t.Fatalf("favorite lost after batch rerun: repo=%+v err=%v", repo, err)
	}
	// FTS triggers must have populated the index for batch-inserted rows.
	res, err := s.ListRepos(model.ListQuery{Q: "mcp server", Page: 1, PageSize: 100, Archived: "exclude", Sort: "relevance"})
	if err != nil {
		t.Fatalf("ListRepos: %v", err)
	}
	if res.Total < 75 {
		t.Fatalf("FTS hits=%d, want >= 75", res.Total)
	}
	if stale, _ := s.FTSStaleCount(); stale != 0 {
		t.Fatalf("FTS stale=%d, want 0", stale)
	}
	if ic, _ := s.IntegrityCheck(); ic != "ok" {
		t.Fatalf("integrity=%s", ic)
	}
}