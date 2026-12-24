package github

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSearchRepositoriesRequestAndParsing(t *testing.T) {
	var gotQuery, gotSort, gotOrder, gotPerPage, gotPage, gotAuth, gotUA, gotAccept, gotVersion string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/search/repositories" {
			t.Errorf("path=%s", r.URL.Path)
		}
		q := r.URL.Query()
		gotQuery, gotSort, gotOrder = q.Get("q"), q.Get("sort"), q.Get("order")
		gotPerPage, gotPage = q.Get("per_page"), q.Get("page")
		gotAuth = r.Header.Get("Authorization")
		gotUA = r.Header.Get("User-Agent")
		gotAccept = r.Header.Get("Accept")
		gotVersion = r.Header.Get("X-GitHub-Api-Version")
		w.Header().Set("X-RateLimit-Limit", "30")
		w.Header().Set("X-RateLimit-Remaining", "29")
		w.Header().Set("X-RateLimit-Reset", "1790000000")
		_, _ = w.Write([]byte(`{
			"total_count": 123,
			"incomplete_results": false,
			"items": [
				{"id": 1, "full_name": "owner/one", "name": "one", "owner": {"login": "owner"}, "description": "desc one",
				 "html_url": "https://github.com/owner/one", "language": "Go", "topics": ["mcp","ai"], "stargazers_count": 500,
				 "forks_count": 20, "open_issues_count": 3, "license": {"spdx_id": "MIT", "name": "MIT License"},
				 "archived": false, "fork": false, "created_at": "2024-01-01T00:00:00Z", "updated_at": "2026-12-01T00:00:00Z", "pushed_at": "2026-12-20T00:00:00Z"},
				{"id": 2, "full_name": "owner/two", "name": "", "owner": {"login": ""}, "description": null,
				 "html_url": "https://github.com/owner/two", "language": null, "topics": [], "stargazers_count": 10,
				 "forks_count": 0, "open_issues_count": 0, "license": {"spdx_id": "NOASSERTION", "name": "Custom License"},
				 "archived": true, "fork": true, "created_at": "2020-01-01T00:00:00Z", "updated_at": "2020-02-01T00:00:00Z", "pushed_at": "2020-03-01T00:00:00Z"},
				{"id": 3, "full_name": "owner/three", "name": "three", "owner": {"login": "owner"}, "description": "no license",
				 "html_url": "https://github.com/owner/three", "language": "Python", "topics": null, "stargazers_count": 0,
				 "forks_count": 0, "open_issues_count": 0, "license": null, "archived": false, "fork": false}
			]
		}`))
	}))
	defer srv.Close()

	c := NewClient("secret-token")
	c.BaseURL = srv.URL
	c.MinInterval = 0
	resp, err := c.SearchRepositories(context.Background(), "topic:mcp stars:>100", 1, 100)
	if err != nil {
		t.Fatalf("SearchRepositories: %v", err)
	}
	if gotQuery != "topic:mcp stars:>100" || gotSort != "stars" || gotOrder != "desc" || gotPerPage != "100" || gotPage != "1" {
		t.Fatalf("request params wrong: q=%q sort=%q order=%q per_page=%q page=%q", gotQuery, gotSort, gotOrder, gotPerPage, gotPage)
	}
	if gotAuth != "Bearer secret-token" {
		t.Fatalf("Authorization=%q", gotAuth)
	}
	if !strings.Contains(gotUA, "OpenAtlas/") || gotAccept != "application/vnd.github+json" || gotVersion != "2022-11-28" {
		t.Fatalf("headers wrong: UA=%q Accept=%q Version=%q", gotUA, gotAccept, gotVersion)
	}
	if resp.TotalCount != 123 || len(resp.Items) != 3 || resp.IncompleteResults {
		t.Fatalf("response header fields wrong: %+v", resp)
	}
	if resp.Rate.Limit != 30 || resp.Rate.Remaining != 29 {
		t.Fatalf("rate info wrong: %+v", resp.Rate)
	}
	it := resp.Items[0]
	if it.ID != 1 || it.Owner != "owner" || it.Name != "one" || it.Stars != 500 || it.Forks != 20 || it.OpenIssues != 3 || it.License != "MIT" || len(it.Topics) != 2 || it.PushedAt == "" {
		t.Fatalf("item 1 mapping wrong: %+v", it)
	}
	it2 := resp.Items[1]
	if it2.Owner != "owner" || it2.Name != "two" || it2.License != "Custom License" || !it2.Archived || !it2.Fork {
		t.Fatalf("item 2 mapping wrong: %+v", it2)
	}
	if resp.Items[2].License != "" || resp.Items[2].Topics != nil {
		t.Fatalf("item 3 mapping wrong: %+v", resp.Items[2])
	}
}

func TestAnonClientHasNoAuthHeaderAndSlowInterval(t *testing.T) {
	var authSeen bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			authSeen = true
		}
		_, _ = w.Write([]byte(`{"total_count":0,"incomplete_results":false,"items":[]}`))
	}))
	defer srv.Close()
	c := NewClient("")
	if c.MinInterval != 6500*time.Millisecond {
		t.Fatalf("anon interval=%s, want 6.5s", c.MinInterval)
	}
	if NewClient("tok").MinInterval != 2200*time.Millisecond {
		t.Fatalf("token interval wrong")
	}
	c.BaseURL = srv.URL
	c.MinInterval = 0
	if _, err := c.SearchRepositories(context.Background(), "x", 1, 10); err != nil {
		t.Fatal(err)
	}
	if authSeen {
		t.Fatalf("anonymous client sent Authorization header")
	}
}

func TestRateLimitErrors(t *testing.T) {
	now := time.Unix(1790000000, 0).UTC()
	tests := []struct {
		name       string
		status     int
		headers    map[string]string
		body       string
		wantRate   bool
		wantRetry  time.Duration
	}{
		{"primary-exhausted", 403, map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": "1790000060"}, `{"message":"API rate limit exceeded"}`, true, 60 * time.Second},
		{"secondary-retry-after", 403, map[string]string{"Retry-After": "7"}, `{"message":"You have exceeded a secondary rate limit"}`, true, 7 * time.Second},
		{"429", 429, map[string]string{"Retry-After": "3"}, `{"message":"Too many requests"}`, true, 3 * time.Second},
		{"forbidden-non-rate", 403, map[string]string{"X-RateLimit-Remaining": "10"}, `{"message":"Forbidden"}`, false, 0},
		{"server-error", 500, map[string]string{}, `{"message":"boom"}`, false, 0},
		{"not-found", 404, map[string]string{}, `not json`, false, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				for k, v := range tc.headers {
					w.Header().Set(k, v)
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			c := NewClient("")
			c.BaseURL = srv.URL
			c.MinInterval = 0
			c.Now = func() time.Time { return now }
			_, err := c.SearchRepositories(context.Background(), "q", 1, 10)
			var apiErr *APIError
			if !errors.As(err, &apiErr) {
				t.Fatalf("expected APIError, got %T %v", err, err)
			}
			if apiErr.StatusCode != tc.status || apiErr.RateLimited != tc.wantRate {
				t.Fatalf("status=%d rateLimited=%v, want %d/%v", apiErr.StatusCode, apiErr.RateLimited, tc.status, tc.wantRate)
			}
			if tc.wantRate {
				if apiErr.RetryAfter != tc.wantRetry {
					t.Fatalf("RetryAfter=%s, want %s", apiErr.RetryAfter, tc.wantRetry)
				}
			}
			if len(apiErr.Message) > 320 {
				t.Fatalf("error message not truncated: %d", len(apiErr.Message))
			}
		})
	}
}

func TestInvalidJSONResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{not json`))
	}))
	defer srv.Close()
	c := NewClient("")
	c.BaseURL = srv.URL
	c.MinInterval = 0
	if _, err := c.SearchRepositories(context.Background(), "q", 1, 10); err == nil {
		t.Fatalf("expected decode error")
	}
}

func TestThrottleUsesInjectedClock(t *testing.T) {
	now := time.Unix(1000, 0)
	var sleeps []time.Duration
	c := &Client{MinInterval: 100 * time.Millisecond, Now: func() time.Time { return now }, Sleep: func(ctx context.Context, d time.Duration) error {
		sleeps = append(sleeps, d)
		now = now.Add(d)
		return nil
	}}
	for i := 0; i < 3; i++ {
		if err := c.Throttle(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if len(sleeps) != 2 || sleeps[0] != 100*time.Millisecond || sleeps[1] != 100*time.Millisecond {
		t.Fatalf("sleeps=%v, want two 100ms waits (first call immediate)", sleeps)
	}
}

func TestDefaultQueriesAreWellFormed(t *testing.T) {
	qs := DefaultQueries()
	if len(qs) < 30 {
		t.Fatalf("expected broad query set, got %d", len(qs))
	}
	seen := map[string]bool{}
	for _, q := range qs {
		if q.ID == "" || q.Query == "" {
			t.Fatalf("empty query entry: %+v", q)
		}
		if seen[q.ID] {
			t.Fatalf("duplicate query ID %q", q.ID)
		}
		seen[q.ID] = true
	}
}

func TestSearchResponseRoundTripJSON(t *testing.T) {
	// Guard against accidental struct tag changes in the GitHub payload decoder.
	raw := `{"id":42,"full_name":"a/b","name":"b","owner":{"login":"a"},"description":"d","html_url":"https://github.com/a/b","language":"Go","topics":["x"],"stargazers_count":9,"forks_count":1,"open_issues_count":2,"license":{"spdx_id":"MIT"},"archived":false,"fork":false,"created_at":"c","updated_at":"u","pushed_at":"p"}`
	var it searchItem
	if err := json.Unmarshal([]byte(raw), &it); err != nil {
		t.Fatal(err)
	}
	if it.ID != 42 || it.Owner.Login != "a" || it.License.SPDXID != "MIT" || it.StargazersCount != 9 {
		t.Fatalf("unmarshal mismatch: %+v", it)
	}
}