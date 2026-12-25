package collector

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"openatlas/internal/database"
	"openatlas/internal/github"
)

type ghItem struct {
	ID              int64    `json:"id"`
	FullName        string   `json:"full_name"`
	Name            string   `json:"name"`
	Owner           struct{ Login string `json:"login"` } `json:"owner"`
	Description     string   `json:"description"`
	HTMLURL         string   `json:"html_url"`
	Language        string   `json:"language"`
	Topics          []string `json:"topics"`
	StargazersCount int      `json:"stargazers_count"`
	ForksCount      int      `json:"forks_count"`
	OpenIssuesCount int      `json:"open_issues_count"`
	License         *struct {
		SPDXID string `json:"spdx_id"`
		Name   string `json:"name"`
	} `json:"license"`
	Archived  bool   `json:"archived"`
	Fork      bool   `json:"fork"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
	PushedAt  string `json:"pushed_at"`
}

func makeItem(id int64, fullName, desc string, stars int) ghItem {
	parts := strings.SplitN(fullName, "/", 2)
	it := ghItem{ID: id, FullName: fullName, Description: desc, HTMLURL: "https://github.com/" + fullName, Language: "Go",
		Topics: []string{"automation"}, StargazersCount: stars, CreatedAt: "2024-01-01T00:00:00Z", UpdatedAt: "2026-12-01T00:00:00Z", PushedAt: "2026-12-20T00:00:00Z"}
	if len(parts) == 2 {
		it.Owner.Login, it.Name = parts[0], parts[1]
	}
	it.License = &struct {
		SPDXID string `json:"spdx_id"`
		Name   string `json:"name"`
	}{SPDXID: "MIT"}
	return it
}

func writeSearch(w http.ResponseWriter, items ...ghItem) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-RateLimit-Limit", "10")
	w.Header().Set("X-RateLimit-Remaining", "8")
	_ = json.NewEncoder(w).Encode(map[string]any{"total_count": len(items), "incomplete_results": false, "items": items})
}

func newCollectorTestStore(t *testing.T) *database.Store {
	t.Helper()
	dir := t.TempDir()
	s, err := database.Open(filepath.Join(dir, "test.db"), filepath.Join(dir, "backups"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func baseOpts(backupDir string) Options {
	return Options{
		Queries:       []github.SearchQuery{{ID: "q1", Query: "q1"}, {ID: "q2", Query: "q2"}},
		MaxRepos:      1000,
		BackupDir:     backupDir,
		BackupKeep:    3,
		SyncKeep:      50,
		MaxRateRetry:  2,
		MaxOtherRetry: 0,
		PerPage:       100,
		Logger:        log.New(io.Discard, "", 0),
		Sleep:         func(ctx context.Context, d time.Duration) error { return nil },
	}
}

func mockClient(baseURL string) *github.Client {
	c := github.NewClient("")
	c.BaseURL = baseURL
	c.MinInterval = 0
	return c
}

func TestRunSuccessMaintenanceAndCounts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("q") {
		case "q1":
			bad := makeItem(3, "bad/repo", "bad url", 1)
			bad.HTMLURL = "javascript:alert(1)"
			writeSearch(w, makeItem(1, "acme/one", "first repo", 100), makeItem(2, "acme/two", "second repo", 200), bad)
		case "q2":
			writeSearch(w, makeItem(2, "acme/two", "second repo updated", 250), makeItem(4, "acme/four", "fourth repo", 50))
		default:
			t.Errorf("unexpected query %q", r.URL.Query().Get("q"))
		}
	}))
	defer srv.Close()

	store := newCollectorTestStore(t)
	backupDir := filepath.Join(t.TempDir(), "backups")
	opts := baseOpts(backupDir)
	var progresses []Progress
	opts.OnProgress = func(p Progress) { progresses = append(progresses, p) }
	cl := &Collector{Store: store, Client: mockClient(srv.URL), Opts: opts}
	res, err := cl.Run(context.Background(), "manual")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Run == nil || res.Run.Status != "success" || res.Run.QueriesDone != 2 || res.Run.QueriesTotal != 2 {
		t.Fatalf("run=%+v", res.Run)
	}
	if res.Run.Requests != 2 || res.Run.ReposSeen != 5 || res.Run.ReposUpserted != 4 || res.Run.ReposNew != 3 {
		t.Fatalf("counters wrong: %+v", res.Run)
	}
	total, _, _ := store.CountRepos()
	if total != 3 {
		t.Fatalf("stored total=%d, want 3 (invalid URL skipped, dup merged)", total)
	}
	if r2, err := store.GetRepo(2); err != nil || r2.Stars != 250 {
		t.Fatalf("repo 2 not updated: %+v err=%v", r2, err)
	}
	if res.Maintenance.BackupFile == "" {
		t.Fatalf("expected backup file after sync")
	}
	if len(progresses) < 3 {
		t.Fatalf("expected progress callbacks, got %d", len(progresses))
	}
	if progresses[0].RunID == 0 || progresses[0].Message != "sync started" {
		t.Fatalf("first progress=%+v", progresses[0])
	}
	last, _ := store.LastSyncRun()
	if last == nil || last.Status != "success" || last.FinishedAt == "" {
		t.Fatalf("last sync run=%+v", last)
	}
}

func TestRunRateLimitRetriesWithBackoff(t *testing.T) {
	var attempts int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&attempts, 1) == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message":"You have exceeded a secondary rate limit"}`))
			return
		}
		writeSearch(w, makeItem(1, "acme/one", "first", 10))
	}))
	defer srv.Close()
	store := newCollectorTestStore(t)
	opts := baseOpts("")
	opts.Queries = opts.Queries[:1]
	var slept []time.Duration
	opts.Sleep = func(ctx context.Context, d time.Duration) error { slept = append(slept, d); return nil }
	cl := &Collector{Store: store, Client: mockClient(srv.URL), Opts: opts}
	res, err := cl.Run(context.Background(), "scheduled")
	if err != nil {
		t.Fatal(err)
	}
	if res.Run.Status != "success" || res.Run.Requests != 2 || res.Run.QueriesDone != 1 {
		t.Fatalf("run=%+v", res.Run)
	}
	if len(slept) != 1 || slept[0] != time.Second {
		t.Fatalf("backoff sleeps=%v, want [1s]", slept)
	}
	if res.Run.Trigger != "scheduled" {
		t.Fatalf("trigger=%q", res.Run.Trigger)
	}
}

func TestRunPartialAndFailedStatuses(t *testing.T) {
	t.Run("partial", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("q") == "q1" {
				writeSearch(w, makeItem(1, "acme/one", "ok", 10))
				return
			}
			w.Header().Set("X-RateLimit-Remaining", "5")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"message":"boom"}`))
		}))
		defer srv.Close()
		store := newCollectorTestStore(t)
		opts := baseOpts("")
		opts.MaxOtherRetry = 0
		cl := &Collector{Store: store, Client: mockClient(srv.URL), Opts: opts}
		res, err := cl.Run(context.Background(), "manual")
		if err != nil {
			t.Fatal(err)
		}
		if res.Run.Status != "partial" || res.Run.QueriesDone != 1 || res.Run.NextRetryAt == "" || !strings.Contains(res.Run.ErrorMessage, "q2") {
			t.Fatalf("run=%+v", res.Run)
		}
		if _, err := time.Parse(time.RFC3339, res.Run.NextRetryAt); err != nil {
			t.Fatalf("next_retry_at not RFC3339: %q", res.Run.NextRetryAt)
		}
		total, _, _ := store.CountRepos()
		if total != 1 {
			t.Fatalf("partial stored %d repos, want 1", total)
		}
	})
	t.Run("failed", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"message":"down"}`))
		}))
		defer srv.Close()
		store := newCollectorTestStore(t)
		opts := baseOpts("")
		opts.MaxOtherRetry = 0
		cl := &Collector{Store: store, Client: mockClient(srv.URL), Opts: opts}
		res, err := cl.Run(context.Background(), "manual")
		if err != nil {
			t.Fatal(err)
		}
		if res.Run.Status != "failed" || res.Run.QueriesDone != 0 || res.Run.ErrorMessage == "" || res.Run.NextRetryAt == "" {
			t.Fatalf("run=%+v", res.Run)
		}
	})
}

func TestRunTrimMaxReposAndBackup(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeSearch(w, makeItem(1, "acme/a", "a", 10), makeItem(2, "acme/b", "b", 30), makeItem(3, "acme/c", "c", 20))
	}))
	defer srv.Close()
	store := newCollectorTestStore(t)
	backupDir := filepath.Join(t.TempDir(), "backups")
	opts := baseOpts(backupDir)
	opts.Queries = opts.Queries[:1]
	opts.MaxRepos = 2
	cl := &Collector{Store: store, Client: mockClient(srv.URL), Opts: opts}
	res, err := cl.Run(context.Background(), "manual")
	if err != nil {
		t.Fatal(err)
	}
	if res.Maintenance.ReposTrimmed != 1 {
		t.Fatalf("trimmed=%d, want 1", res.Maintenance.ReposTrimmed)
	}
	if _, err := store.GetRepo(1); err != database.ErrNotFound {
		t.Fatalf("lowest-star repo 1 should be trimmed, err=%v", err)
	}
	total, _, _ := store.CountRepos()
	if total != 2 {
		t.Fatalf("total=%d, want 2", total)
	}
	if res.Maintenance.BackupFile == "" {
		t.Fatalf("backup file missing")
	}
}

func TestRunContextCancelStopsQuickly(t *testing.T) {
	started := make(chan struct{})
	once := sync.Once{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		once.Do(func() { close(started) })
		<-r.Context().Done()
	}))
	defer srv.Close()
	store := newCollectorTestStore(t)
	opts := baseOpts("")
	opts.Queries = opts.Queries[:1]
	opts.MaxOtherRetry = 0
	cl := &Collector{Store: store, Client: mockClient(srv.URL), Opts: opts}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	var res *RunResult
	var err error
	go func() {
		res, err = cl.Run(ctx, "manual")
		close(done)
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("mock server never received request")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("collector did not stop after context cancel")
	}
	if err != nil {
		t.Fatalf("Run returned err: %v", err)
	}
	if res.Run.Status != "failed" || res.Run.QueriesDone != 0 {
		t.Fatalf("canceled run=%+v", res.Run)
	}
	if !strings.Contains(res.Run.ErrorMessage, "context canceled") {
		t.Fatalf("error message=%q, want context canceled", res.Run.ErrorMessage)
	}
}

func TestToRawRepoValidationAndSanitization(t *testing.T) {
	longDesc := strings.Repeat("机", 2100) + "\x00\x01"
	it := github.SearchItem{ID: 9, FullName: "o/r", Owner: "o", Name: "r", Description: longDesc, HTMLURL: "https://github.com/o/r",
		Language: "Go", Topics: []string{"a", "", " b ", "c", "d", "e", "f", "g", "h", "i", "j", "k", "l", "m", "n", "o", "p", "q", "r", "s", "t", "u", "v"}, Stars: -5, Forks: -1, OpenIssues: -2}
	raw, ok := ToRawRepo(it, "2026-01-01T00:00:00Z")
	if !ok {
		t.Fatal("valid repo rejected")
	}
	if len([]rune(raw.Description)) != 600 {
		t.Fatalf("description rune len=%d, want truncated to 600", len([]rune(raw.Description)))
	}
	if strings.ContainsAny(raw.Description, "\x00\x01") {
		t.Fatalf("control chars not stripped")
	}
	if raw.Stars != 0 || raw.Forks != 0 || raw.OpenIssues != 0 {
		t.Fatalf("negative counters not clamped: %+v", raw)
	}
	if len(raw.Topics) != 20 {
		t.Fatalf("topics len=%d, want capped at 20", len(raw.Topics))
	}
	invalid := []string{
		"javascript:alert(1)", "http://github.com/a/b", "https://gitlab.com/a/b", "https://github.com/a",
		"https://github.com/a/b?x=1", "https://github.com/a/b#frag", "https://user@github.com/a/b", "https://github.com:443/a/b", "",
		"https://GITHUB.com/a/b/", "https://github.com/a/b/", "https://github.com/a/b/tree/main",
		"https://github.com/a/other", // must match the item's own full_name
	}
	for _, u := range invalid {
		it.HTMLURL = u
		if _, ok := ToRawRepo(it, "x"); ok {
			t.Fatalf("URL %q should be rejected", u)
		}
	}
	for _, u := range []string{"https://github.com/o/r", "https://github.com/O/R"} {
		it.HTMLURL = u
		if got, ok := ToRawRepo(it, "x"); !ok || got.HTMLURL != "https://github.com/o/r" {
			t.Fatalf("URL %q should be accepted and canonicalized, got ok=%v url=%q", u, ok, got.HTMLURL)
		}
	}
	if !ValidGitHubURL("https://github.com/a/b") || ValidGitHubURL("http://github.com/a/b") {
		t.Fatalf("ValidGitHubURL mismatch")
	}
	// Owner/name fallback from full_name.
	it2 := github.SearchItem{ID: 10, FullName: "owner/name", Description: "d", HTMLURL: "https://github.com/owner/name"}
	raw2, ok := ToRawRepo(it2, "t")
	if !ok || raw2.Owner != "owner" || raw2.Name != "name" {
		t.Fatalf("owner/name fallback failed: %+v", raw2)
	}
}

func TestRunRequiresDependencies(t *testing.T) {
	cl := &Collector{}
	if _, err := cl.Run(context.Background(), "manual"); err == nil {
		t.Fatal("expected error without store/client")
	}
}