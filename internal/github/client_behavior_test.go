package github

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestParseRateHeaderAbsenceIsNotZeroRemaining(t *testing.T) {
	now := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	ri, zero := parseRate(http.Header{}, now)
	if ri.RemainingKnown || zero {
		t.Fatalf("absent header must stay unknown: %+v zero=%v", ri, zero)
	}
	h := http.Header{}
	h.Set("X-RateLimit-Remaining", "0")
	h.Set("X-RateLimit-Reset", "1766620800")
	ri, zero = parseRate(h, now)
	if !ri.RemainingKnown || !ri.ResetKnown || !zero {
		t.Fatalf("explicit zero remaining not detected: %+v zero=%v", ri, zero)
	}
}

func TestRateLimitRetryAfterNotTruncated(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "3600")
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"message":"API rate limit exceeded for test"}`))
	}))
	defer srv.Close()
	c := NewClient("")
	c.BaseURL = srv.URL
	c.MinInterval = 0
	_, err := c.SearchRepositories(context.Background(), "x", 1, 10)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || !apiErr.RateLimited {
		t.Fatalf("err=%v want rate limited APIError", err)
	}
	if apiErr.RetryAfter != time.Hour {
		t.Fatalf("RetryAfter=%s, want exact 1h (no 16m truncation)", apiErr.RetryAfter)
	}
	if !apiErr.RemainingKnown || apiErr.Remaining != 0 {
		t.Fatalf("rate metadata lost: %+v", apiErr)
	}
}

func TestRateLimitRetryAfterHTTPDate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reset := time.Now().UTC().Add(3 * time.Minute).Truncate(time.Second)
		w.Header().Set("Retry-After", reset.Format(http.TimeFormat))
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"message":"secondary rate limit"}`))
	}))
	defer srv.Close()
	c := NewClient("")
	c.BaseURL = srv.URL
	c.MinInterval = 0
	_, err := c.SearchRepositories(context.Background(), "x", 1, 10)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || !apiErr.RateLimited {
		t.Fatalf("err=%v want rate limited APIError", err)
	}
	if apiErr.RetryAfter < 2*time.Minute || apiErr.RetryAfter > 3*time.Minute+5*time.Second {
		t.Fatalf("HTTP-date Retry-After parsed as %s", apiErr.RetryAfter)
	}
}

func TestSearchRateRemainingKnownFromServer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"total_count":0,"incomplete_results":false,"items":[]}`))
	}))
	defer srv.Close()
	c := NewClient("")
	c.BaseURL = srv.URL
	c.MinInterval = 0
	resp, err := c.SearchRepositories(context.Background(), "x", 1, 10)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Rate.RemainingKnown {
		t.Fatalf("missing header should not claim remaining known: %+v", resp.Rate)
	}
}

func TestNormalizeSearchItemLicenseSemantics(t *testing.T) {
	cases := []struct {
		name string
		lic  *struct {
			SPDXID string `json:"spdx_id"`
			Name   string `json:"name"`
		}
		want string
	}{
		{"noassertion-other", &struct {
			SPDXID string `json:"spdx_id"`
			Name   string `json:"name"`
		}{SPDXID: "NOASSERTION", Name: "Other"}, "Other"},
		{"noassertion-custom", &struct {
			SPDXID string `json:"spdx_id"`
			Name   string `json:"name"`
		}{SPDXID: "NOASSERTION", Name: "Custom License"}, "Custom License"},
		{"noassertion-only", &struct {
			SPDXID string `json:"spdx_id"`
			Name   string `json:"name"`
		}{SPDXID: "NOASSERTION"}, ""},
		{"other-spdx", &struct {
			SPDXID string `json:"spdx_id"`
			Name   string `json:"name"`
		}{SPDXID: "OTHER", Name: "Other"}, "OTHER"},
		{"mit", &struct {
			SPDXID string `json:"spdx_id"`
			Name   string `json:"name"`
		}{SPDXID: "MIT", Name: "MIT License"}, "MIT"},
		{"absent", nil, ""},
	}
	// Client preserves GitHub's explicit signals; DB normalization then maps
	// OTHER/Other -> "Other", NOASSERTION -> "" (verified in database tests).
	for _, tc := range cases {
		it := searchItem{License: tc.lic}
		got := normalizeSearchItem(it).License
		if got != tc.want {
			t.Errorf("%s: license=%q want %q", tc.name, got, tc.want)
		}
	}
}

func TestGetRepositoryByIDVerified(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/repositories/42":
			_, _ = w.Write([]byte(`{"id":42,"full_name":"acme/renamed","name":"renamed","owner":{"login":"acme"},"html_url":"https://github.com/acme/renamed","description":"d","stargazers_count":3}`))
		case "/repositories/43":
			// Wrong id in response must be rejected.
			_, _ = w.Write([]byte(`{"id":999,"full_name":"acme/other","name":"other","owner":{"login":"acme"},"html_url":"https://github.com/acme/other"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"Not Found"}`))
		}
	}))
	defer srv.Close()
	c := NewClient("")
	c.BaseURL = srv.URL
	c.MinInterval = 0
	item, _, err := c.GetRepositoryByID(context.Background(), 42)
	if err != nil || item.ID != 42 || item.FullName != "acme/renamed" {
		t.Fatalf("GetRepositoryByID(42)=%+v err=%v", item, err)
	}
	if _, _, err := c.GetRepositoryByID(context.Background(), 43); err == nil {
		t.Fatalf("mismatched repository id must fail")
	}
	_, _, err = c.GetRepositoryByID(context.Background(), 44)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != 404 {
		t.Fatalf("404 err=%v", err)
	}
}