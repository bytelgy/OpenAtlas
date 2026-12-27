package collector

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"openatlas/internal/database"
	"openatlas/internal/github"
	"openatlas/internal/model"
)

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func TestRunFailureIsolationIncompleteAndExplicitRetry(t *testing.T) {
	var mu sync.Mutex
	hits := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/repositories/") {
			t.Errorf("unexpected review request %s", r.URL.Path)
			writeJSON(w, 404, map[string]any{"message": "Not Found"})
			return
		}
		q := r.URL.Query().Get("q")
		mu.Lock()
		hits[q]++
		mu.Unlock()
		switch q {
		case "q1":
			writeJSON(w, 500, map[string]any{"message": "server error"})
		case "q2":
			w.Header().Set("Retry-After", "3600")
			w.Header().Set("X-RateLimit-Remaining", "0")
			writeJSON(w, 403, map[string]any{"message": "API rate limit exceeded"})
		case "q3":
			writeJSON(w, 200, map[string]any{
				"total_count": 1, "incomplete_results": true,
				"items": []ghItem{makeItem(10, "acme/partial", "automation workflow tool", 7)},
			})
		}
	}))
	defer srv.Close()

	store := newCollectorTestStore(t)
	dataDir := filepath.Dir(store.Path())
	sleeps := 0
	opts := baseOpts(filepath.Join(dataDir, "backups"))
	opts.DataDir = dataDir
	opts.MaxOtherRetry = 0
	opts.MaxRateWait = 15 * time.Minute
	opts.ReviewLimit = -1 // disable review for this test
	opts.Sleep = func(ctx context.Context, d time.Duration) error { sleeps++; return nil }
	fixedNow := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	opts.Now = func() time.Time { return fixedNow }
	opts.Queries = []github.SearchQuery{{ID: "a", Query: "q1"}, {ID: "b", Query: "q2"}, {ID: "c", Query: "q3"}}
	cl := &Collector{Store: store, Client: mockClient(srv.URL), Opts: opts}
	res, err := cl.Run(context.Background(), "manual")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if sleeps != 0 {
		t.Fatalf("long upstream wait (3600s > MaxRateWait) must not sleep/truncate; sleeps=%d", sleeps)
	}
	run := res.Run
	if run.Status != "partial" || run.QueriesDone != 1 || run.QueriesFailed != 2 || run.QueriesIncomplete != 1 || run.QueriesTotal != 3 {
		t.Fatalf("run counters wrong: %+v", run)
	}
	if !strings.Contains(run.ErrorMessage, "failed_queries=2") || !strings.Contains(run.ErrorMessage, "incomplete_queries=1") {
		t.Fatalf("error_message missing structured counts: %q", run.ErrorMessage)
	}
	if run.MaintenanceJSON == "" || run.NextRetryAt == "" {
		t.Fatalf("maintenance json / next_retry missing: %+v", run)
	}
	wantRetry := fixedNow.Add(time.Hour).Format(time.RFC3339)
	if run.NextRetryAt != wantRetry {
		t.Fatalf("next_retry_at=%q, want explicit upstream wait %q", run.NextRetryAt, wantRetry)
	}
	// Failed queries did not stop the later successful query.
	if _, err := store.GetRepo(10); err != nil {
		t.Fatalf("item from q3 not stored after earlier failures: %v", err)
	}
	if res.Maintenance.BackupFile == "" {
		t.Fatalf("maintenance should have produced a verified backup: %+v", res.Maintenance)
	}
	// Each query attempted once (no retries configured for 500, long rate limit stops immediately).
	mu.Lock()
	defer mu.Unlock()
	if hits["q1"] != 1 || hits["q2"] != 1 || hits["q3"] != 1 {
		t.Fatalf("query hit counts: %v", hits)
	}
}

func TestRunShortRateLimitWaitRetriedExactly(t *testing.T) {
	var mu sync.Mutex
	attempts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		attempts++
		n := attempts
		mu.Unlock()
		if n == 1 {
			w.Header().Set("Retry-After", "120")
			w.Header().Set("X-RateLimit-Remaining", "0")
			writeJSON(w, 403, map[string]any{"message": "API rate limit exceeded"})
			return
		}
		writeSearch(w, makeItem(20, "acme/retry-ok", "automation workflow", 5))
	}))
	defer srv.Close()
	store := newCollectorTestStore(t)
	dataDir := filepath.Dir(store.Path())
	var slept []time.Duration
	opts := baseOpts(filepath.Join(dataDir, "backups"))
	opts.DataDir = dataDir
	opts.MaxRateWait = 10 * time.Minute
	opts.MaxRateRetry = 2
	opts.ReviewLimit = -1
	opts.Queries = []github.SearchQuery{{ID: "q1", Query: "q1"}}
	opts.Sleep = func(ctx context.Context, d time.Duration) error { slept = append(slept, d); return nil }
	cl := &Collector{Store: store, Client: mockClient(srv.URL), Opts: opts}
	res, err := cl.Run(context.Background(), "manual")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Run.Status != "success" || res.Run.Requests != 2 {
		t.Fatalf("run=%+v", res.Run)
	}
	// Wait must be at least the full upstream Retry-After (120s), never truncated.
	if len(slept) != 1 || slept[0] < 120*time.Second {
		t.Fatalf("slept=%v, want one exact wait >= 120s", slept)
	}
	if _, err := store.GetRepo(20); err != nil {
		t.Fatalf("retry did not store repo: %v", err)
	}
}

func TestRunReviewRotationAndFavoriteInvalidation(t *testing.T) {
	var mu sync.Mutex
	reviewHits := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/search/repositories" {
			writeJSON(w, 200, map[string]any{"total_count": 0, "incomplete_results": false, "items": []ghItem{}})
			return
		}
		mu.Lock()
		reviewHits[r.URL.Path]++
		mu.Unlock()
		switch r.URL.Path {
		case "/repositories/100":
			it := makeItem(100, "acme/fav-old", "automation workflow favorite reviewed and updated", 11)
			it.Description = "automation workflow favorite reviewed and updated"
			writeJSON(w, 200, it)
		case "/repositories/200":
			writeJSON(w, 404, map[string]any{"message": "Not Found"})
		case "/repositories/201":
			writeJSON(w, 500, map[string]any{"message": "boom"})
		default:
			t.Errorf("unexpected review path %s", r.URL.Path)
			writeJSON(w, 404, map[string]any{"message": "Not Found"})
		}
	}))
	defer srv.Close()
	store := newCollectorTestStore(t)
	fixedNow := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	// Insert stale records using explicit RawRepo literals.
	_, _, err := store.UpsertRepos(rawLiterals("acme/fav-old", 100, "automation workflow", 10, "2026-12-25T00:00:00Z"))
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = store.UpsertRepos(rawLiterals("acme/fav-recent", 101, "automation workflow", 9, "2026-12-25T00:00:00Z"))
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = store.UpsertRepos(rawLiterals("acme/stale-del", 200, "automation workflow", 8, "2026-12-25T00:00:00Z"))
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = store.UpsertRepos(rawLiterals("acme/stale-net", 201, "automation workflow", 7, "2026-12-25T00:00:00Z"))
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = store.UpsertRepos(rawLiterals("acme/stale-later", 202, "automation workflow", 6, "2026-12-25T00:00:00Z"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetFavorite(100, true); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetFavorite(101, true); err != nil {
		t.Fatal(err)
	}
	// Age the records: 100 favorite old, 101 recent, 200/201/202 old in that order.
	for id, stamp := range map[int64]string{
		100: "2020-01-01T00:00:00Z", 101: "2026-12-24T00:00:00Z",
		200: "2020-01-02T00:00:00Z", 201: "2020-01-03T00:00:00Z", 202: "2020-01-04T00:00:00Z",
	} {
		if err := store.MarkRepoReviewAttempt(id, stamp); err != nil {
			t.Fatal(err)
		}
	}
	dataDir := filepath.Dir(store.Path())
	opts := baseOpts(filepath.Join(dataDir, "backups"))
	opts.DataDir = dataDir
	opts.Now = func() time.Time { return fixedNow }
	opts.ReviewLimit = 3
	opts.ReviewStaleAfter = 7 * 24 * time.Hour
	opts.Queries = []github.SearchQuery{{ID: "q", Query: "empty"}}
	cl := &Collector{Store: store, Client: mockClient(srv.URL), Opts: opts}
	res, err := cl.Run(context.Background(), "manual")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	run := res.Run
	if run.Status != "partial" || run.ReviewChecked != 2 || run.ReviewInvalidated != 1 || run.ReviewDeferred != 2 {
		t.Fatalf("review counters wrong: %+v", run)
	}
	if run.QueriesFailed != 0 || run.QueriesDone != 1 {
		t.Fatalf("query counters wrong: %+v", run)
	}
	// Favorite 100 was refreshed from upstream; favorite flag preserved.
	fav, err := store.GetRepo(100)
	if err != nil || !fav.IsFavorite || !strings.Contains(fav.Description, "reviewed and updated") {
		t.Fatalf("reviewed favorite=%+v err=%v", fav, err)
	}
	// Non-favorite 200 confirmed 404 => deleted; 201 network/5xx => kept and attempt advanced (no starvation).
	if _, err := store.GetRepo(200); !errors.Is(err, database.ErrNotFound) {
		t.Fatalf("404 non-favorite not deleted: %v", err)
	}
	still, err := store.GetRepo(201)
	if err != nil || still.LastReviewedAt != fixedNow.Format(time.RFC3339) {
		t.Fatalf("transient-error repo should stay and advance last_reviewed_at: %+v err=%v", still, err)
	}
	// 202 was not selected this round (limit 3). Recent favorite 101 was not eligible.
	if r202, _ := store.GetRepo(202); r202 == nil || r202.LastReviewedAt != "2020-01-04T00:00:00Z" {
		t.Fatalf("unselected repo 202 changed unexpectedly: %+v", r202)
	}
	if hit := reviewHits["/repositories/101"] + reviewHits["/repositories/202"]; hit != 0 {
		t.Fatalf("ineligible/unselected repos reviewed: %v", reviewHits)
	}
	if run.NextRetryAt == "" {
		t.Fatalf("partial run should schedule next retry")
	}
}

func TestRunReviewFavorite404KeptInvalidated(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/search/repositories" {
			writeJSON(w, 200, map[string]any{"total_count": 0, "incomplete_results": false, "items": []ghItem{}})
			return
		}
		if r.URL.Path == "/repositories/300" {
			writeJSON(w, 410, map[string]any{"message": "Gone"})
			return
		}
		writeJSON(w, 404, map[string]any{"message": "Not Found"})
	}))
	defer srv.Close()
	store := newCollectorTestStore(t)
	if _, _, err := store.UpsertRepos(rawLiterals("acme/gone-fav", 300, "automation workflow", 3, "2026-12-25T00:00:00Z")); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetFavorite(300, true); err != nil {
		t.Fatal(err)
	}
	_ = store.MarkRepoReviewAttempt(300, "2020-01-01T00:00:00Z")
	fixedNow := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	dataDir := filepath.Dir(store.Path())
	opts := baseOpts(filepath.Join(dataDir, "backups"))
	opts.DataDir = dataDir
	opts.Now = func() time.Time { return fixedNow }
	opts.ReviewLimit = 2
	opts.Queries = []github.SearchQuery{{ID: "q", Query: "empty"}}
	cl := &Collector{Store: store, Client: mockClient(srv.URL), Opts: opts}
	res, err := cl.Run(context.Background(), "manual")
	if err != nil {
		t.Fatal(err)
	}
	if res.Run.Status != "success" || res.Run.ReviewChecked != 1 || res.Run.ReviewInvalidated != 1 || res.Run.ReviewDeferred != 0 {
		t.Fatalf("run=%+v", res.Run)
	}
	fav, err := store.GetRepo(300)
	if err != nil || !fav.IsFavorite || fav.InvalidatedAt == "" {
		t.Fatalf("404/410 favorite should be kept+invalidated: %+v err=%v", fav, err)
	}
}

func TestRunStopsWhenStorageBlockedOrBudgetTripped(t *testing.T) {
	// Persisted guard blocks before any API call or sync row.
	store := newCollectorTestStore(t)
	dataDir := filepath.Dir(store.Path())
	big := make([]byte, 32*1024)
	if err := os.WriteFile(filepath.Join(dataDir, "big.bin"), big, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := store.RefreshStorageGuard(dataDir, 1000, 1024); err != nil {
		t.Fatal(err)
	}
	opts := baseOpts(filepath.Join(dataDir, "backups"))
	opts.DataDir = dataDir
	opts.Queries = []github.SearchQuery{{ID: "q1", Query: "q1"}}
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true; writeJSON(w, 500, map[string]any{"message": "x"}) }))
	defer srv.Close()
	cl := &Collector{Store: store, Client: mockClient(srv.URL), Opts: opts}
	if _, err := cl.Run(context.Background(), "manual"); !errors.Is(err, database.ErrStorageBlocked) {
		t.Fatalf("Run while blocked err=%v, want ErrStorageBlocked", err)
	}
	if called {
		t.Fatalf("blocked run must not call GitHub")
	}
	if last, _ := store.LastSyncRun(); last != nil {
		t.Fatalf("blocked run must not create sync row: %+v", last)
	}
	_ = os.Remove(filepath.Join(dataDir, "big.bin"))
	if _, err := store.Maintain(database.MaintainOptions{DataDir: dataDir, TotalBudget: 10 << 20}); err != nil {
		t.Fatal(err)
	}

	// Tiny budget: first query's write trips the mid-run guard, remaining queries are not fetched.
	store2 := newCollectorTestStore(t)
	dataDir2 := filepath.Dir(store2.Path())
	var mu sync.Mutex
	reqs := 0
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		reqs++
		mu.Unlock()
		writeSearch(w, makeItem(500, "acme/too-big", "automation workflow", 1))
	}))
	defer srv2.Close()
	opts2 := baseOpts(filepath.Join(dataDir2, "backups"))
	opts2.DataDir = dataDir2
	opts2.TotalBudget = 1
	opts2.DBSoftLimit = 1
	opts2.ReviewLimit = -1
	opts2.Queries = []github.SearchQuery{{ID: "q1", Query: "q1"}, {ID: "q2", Query: "q2"}}
	cl2 := &Collector{Store: store2, Client: mockClient(srv2.URL), Opts: opts2}
	res, err := cl2.Run(context.Background(), "manual")
	if err != nil {
		t.Fatalf("Run tiny budget: %v", err)
	}
	if res.Run.Status != "partial" || res.Run.QueriesDone != 1 || res.Run.QueriesFailed != 0 || !res.Maintenance.Blocked {
		t.Fatalf("tiny-budget run=%+v maint=%+v", res.Run, res.Maintenance)
	}
	if !strings.Contains(res.Run.ErrorMessage, "storage guard") && !strings.Contains(res.Run.ErrorMessage, "maintenance") {
		t.Fatalf("error_message missing storage guard/maintenance detail: %q", res.Run.ErrorMessage)
	}
	mu.Lock()
	gotReqs := reqs
	mu.Unlock()
	if gotReqs != 1 {
		t.Fatalf("remaining query fetched after storage guard trip: requests=%d", gotReqs)
	}
	if blocked, _, _ := store2.StorageBlocked(); !blocked {
		t.Fatalf("guard not persisted after blocked maintenance")
	}
}

func rawLiterals(fullName string, id int64, desc string, stars int64, fetchedAt string) []model.RawRepo {
	owner, name, _ := model.SplitFullName(fullName)
	return []model.RawRepo{{
		ID: id, FullName: fullName, Owner: owner, Name: name, Description: desc,
		HTMLURL: "https://github.com/" + fullName, Language: "Go", Topics: []string{"automation"},
		License: "MIT", Stars: stars, GitHubUpdated: "2026-12-20T00:00:00Z", GitHubPushed: "2026-12-20T00:00:00Z",
		FetchedAt: fetchedAt,
	}}
}