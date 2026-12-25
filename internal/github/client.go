package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// APIError describes a non-200 GitHub response with rate-limit metadata when present.
type APIError struct {
	StatusCode     int
	Message        string
	RateLimited    bool
	RetryAfter     time.Duration
	ResetAt        time.Time
	ResetKnown     bool
	Remaining      int
	RemainingKnown bool
}

func (e *APIError) Error() string {
	if e.RateLimited {
		return fmt.Sprintf("github api rate limited (status %d): %s", e.StatusCode, e.Message)
	}
	return fmt.Sprintf("github api error (status %d): %s", e.StatusCode, e.Message)
}

// RateInfo is the rate-limit snapshot returned by every Search/core call.
// RemainingKnown distinguishes an explicit X-RateLimit-Remaining: 0 from a header
// that was absent altogether.
type RateInfo struct {
	Limit          int
	Remaining      int
	RemainingKnown bool
	ResetAt        time.Time
	ResetKnown     bool
	RetryAfter     time.Duration
}

// Client is a minimal GitHub REST Search/core client with polite throttling.
type Client struct {
	HTTP        *http.Client
	BaseURL     string
	Token       string
	MinInterval time.Duration
	UserAgent   string
	Now         func() time.Time
	Sleep       func(ctx context.Context, d time.Duration) error

	mu   sync.Mutex
	last time.Time
}

// NewClient builds a client with conservative anonymous throttling (6.5s) or
// token throttling (2.2s), matching GitHub Search API limits (10/min anon, 30/min auth).
func NewClient(token string) *Client {
	token = strings.TrimSpace(token)
	interval := 6500 * time.Millisecond
	if token != "" {
		interval = 2200 * time.Millisecond
	}
	return &Client{
		HTTP:        &http.Client{Timeout: 25 * time.Second},
		BaseURL:     "https://api.github.com",
		Token:       token,
		MinInterval: interval,
		UserAgent:   "OpenAtlas/1.0.0-rc2 (+https://github.com; personal self-hosted catalog)",
		Now:         time.Now,
		Sleep:       sleepCtx,
	}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (c *Client) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *Client) sleep(ctx context.Context, d time.Duration) error {
	if c.Sleep != nil {
		return c.Sleep(ctx, d)
	}
	return sleepCtx(ctx, d)
}

// Throttle blocks until the per-client minimum interval since the last request has passed.
func (c *Client) Throttle(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.last.IsZero() && c.MinInterval > 0 {
		wait := c.MinInterval - c.now().Sub(c.last)
		if wait > 0 {
			if err := c.sleep(ctx, wait); err != nil {
				return err
			}
		}
	}
	c.last = c.now()
	return nil
}

type searchResponse struct {
	TotalCount        int          `json:"total_count"`
	IncompleteResults bool         `json:"incomplete_results"`
	Items             []searchItem `json:"items"`
}

type searchItem struct {
	ID       int64  `json:"id"`
	FullName string `json:"full_name"`
	Name     string `json:"name"`
	Owner    struct {
		Login string `json:"login"`
	} `json:"owner"`
	Description     string   `json:"description"`
	HTMLURL         string   `json:"html_url"`
	Language        string   `json:"language"`
	Topics          []string `json:"topics"`
	StargazersCount int64    `json:"stargazers_count"`
	ForksCount      int64    `json:"forks_count"`
	OpenIssuesCount int64    `json:"open_issues_count"`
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

// SearchItem is the exported normalized item returned from SearchRepositories.
type SearchItem struct {
	ID          int64
	FullName    string
	Name        string
	Owner       string
	Description string
	HTMLURL     string
	Language    string
	Topics      []string
	Stars       int64
	Forks       int64
	OpenIssues  int64
	License     string
	Archived    bool
	Fork        bool
	CreatedAt   string
	UpdatedAt   string
	PushedAt    string
}

// SearchResponse is the normalized result set.
type SearchResponse struct {
	TotalCount        int
	IncompleteResults bool
	Items             []SearchItem
	Rate              RateInfo
}

func parseRate(h http.Header, now time.Time) (RateInfo, bool) {
	var ri RateInfo
	if v := strings.TrimSpace(h.Get("X-RateLimit-Limit")); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			ri.Limit = n
		}
	}
	if v := strings.TrimSpace(h.Get("X-RateLimit-Remaining")); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			ri.Remaining = n
			ri.RemainingKnown = true
		}
	}
	if v := strings.TrimSpace(h.Get("X-RateLimit-Reset")); v != "" {
		if sec, err := strconv.ParseInt(v, 10, 64); err == nil {
			ri.ResetAt = time.Unix(sec, 0).UTC()
			ri.ResetKnown = true
		}
	}
	if v := strings.TrimSpace(h.Get("Retry-After")); v != "" {
		if sec, err := strconv.Atoi(v); err == nil && sec >= 0 {
			ri.RetryAfter = time.Duration(sec) * time.Second
		} else if t, err := http.ParseTime(v); err == nil {
			if d := t.Sub(now); d > 0 {
				ri.RetryAfter = d
			}
		}
	}
	return ri, ri.RemainingKnown && ri.Remaining == 0
}

func parseRetryWait(h http.Header, now time.Time, fallback time.Duration) time.Duration {
	if v := strings.TrimSpace(h.Get("Retry-After")); v != "" {
		if sec, err := strconv.Atoi(v); err == nil && sec >= 0 {
			return time.Duration(sec) * time.Second
		}
		if t, err := http.ParseTime(v); err == nil {
			if d := t.Sub(now); d > 0 {
				return d
			}
		}
	}
	if v := strings.TrimSpace(h.Get("X-RateLimit-Reset")); v != "" {
		if sec, err := strconv.ParseInt(v, 10, 64); err == nil {
			if d := time.Unix(sec, 0).Sub(now); d > 0 {
				return d
			}
		}
	}
	return fallback
}

func normalizeSearchItem(it searchItem) SearchItem {
	lic := ""
	if it.License != nil {
		spdx := strings.TrimSpace(it.License.SPDXID)
		name := strings.TrimSpace(it.License.Name)
		switch {
		case spdx != "" && !strings.EqualFold(spdx, "NOASSERTION"):
			lic = spdx
		case strings.EqualFold(spdx, "OTHER") || strings.EqualFold(name, "Other"):
			// GitHub could identify only "Other": keep it explicit and distinguishable
			// from an absent license (empty string = unknown).
			lic = "Other"
		case name != "" && !strings.EqualFold(name, "NOASSERTION"):
			lic = name
		}
	}
	owner := it.Owner.Login
	name := it.Name
	if (owner == "" || name == "") && strings.Contains(it.FullName, "/") {
		parts := strings.SplitN(it.FullName, "/", 2)
		if owner == "" {
			owner = parts[0]
		}
		if name == "" {
			name = parts[1]
		}
	}
	return SearchItem{
		ID: it.ID, FullName: it.FullName, Name: name, Owner: owner,
		Description: it.Description, HTMLURL: it.HTMLURL, Language: it.Language,
		Topics: it.Topics, Stars: it.StargazersCount, Forks: it.ForksCount,
		OpenIssues: it.OpenIssuesCount, License: lic, Archived: it.Archived, Fork: it.Fork,
		CreatedAt: it.CreatedAt, UpdatedAt: it.UpdatedAt, PushedAt: it.PushedAt,
	}
}

func (c *Client) request(ctx context.Context, rawURL string) (*http.Response, []byte, error) {
	if err := c.Throttle(ctx); err != nil {
		return nil, nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, nil, err
	}
	ua := c.UserAgent
	if ua == "" {
		ua = "OpenAtlas/1.0.0-rc2"
	}
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, nil, err
		}
		return nil, nil, fmt.Errorf("github request: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, nil, fmt.Errorf("read github response: %w", err)
	}
	now := c.now().UTC()
	rate, zeroRemaining := parseRate(resp.Header, now)
	if resp.StatusCode != http.StatusOK {
		msg := strings.TrimSpace(string(body))
		var parsed struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(body, &parsed) == nil && parsed.Message != "" {
			msg = parsed.Message
		}
		if len(msg) > 300 {
			msg = msg[:300]
		}
		apiErr := &APIError{
			StatusCode: resp.StatusCode, Message: msg,
			Remaining: rate.Remaining, RemainingKnown: rate.RemainingKnown,
			ResetAt: rate.ResetAt, ResetKnown: rate.ResetKnown,
		}
		lower := strings.ToLower(msg)
		if resp.StatusCode == http.StatusTooManyRequests || (resp.StatusCode == http.StatusForbidden && (zeroRemaining || resp.Header.Get("Retry-After") != "" || strings.Contains(lower, "rate limit") || strings.Contains(lower, "abuse"))) {
			apiErr.RateLimited = true
			// Do not shorten an upstream Retry-After/Reset instruction here. The
			// collector decides whether to sleep exactly this long or stop and
			// schedule the next attempt for that time.
			apiErr.RetryAfter = parseRetryWait(resp.Header, now, 60*time.Second)
		}
		return &http.Response{StatusCode: resp.StatusCode, Header: resp.Header.Clone()}, body, apiErr
	}
	return &http.Response{StatusCode: resp.StatusCode, Header: resp.Header.Clone()}, body, nil
}

// SearchRepositories calls GET /search/repositories for one query/page.
func (c *Client) SearchRepositories(ctx context.Context, query string, page, perPage int) (*SearchResponse, error) {
	if page < 1 {
		page = 1
	}
	if perPage < 1 || perPage > 100 {
		perPage = 100
	}
	u, err := url.Parse(strings.TrimRight(c.BaseURL, "/") + "/search/repositories")
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("q", query)
	q.Set("sort", "stars")
	q.Set("order", "desc")
	q.Set("per_page", strconv.Itoa(perPage))
	q.Set("page", strconv.Itoa(page))
	u.RawQuery = q.Encode()

	resp, body, err := c.request(ctx, u.String())
	if err != nil {
		return nil, err
	}
	now := c.now().UTC()
	rate, _ := parseRate(resp.Header, now)
	var sr searchResponse
	if err := json.Unmarshal(body, &sr); err != nil {
		return nil, fmt.Errorf("decode github response: %w", err)
	}
	out := &SearchResponse{TotalCount: sr.TotalCount, IncompleteResults: sr.IncompleteResults, Rate: rate}
	out.Items = make([]SearchItem, 0, len(sr.Items))
	for _, it := range sr.Items {
		out.Items = append(out.Items, normalizeSearchItem(it))
	}
	return out, nil
}

// GetRepositoryByID calls GET /repositories/{id} to re-verify one known repository
// (used by the bounded lightweight review rotation). A 404/410 confirms removal or
// privatization; rename keeps the same numeric repository ID.
func (c *Client) GetRepositoryByID(ctx context.Context, id int64) (*SearchItem, RateInfo, error) {
	u := strings.TrimRight(c.BaseURL, "/") + "/repositories/" + strconv.FormatInt(id, 10)
	resp, body, err := c.request(ctx, u)
	if err != nil {
		return nil, RateInfo{}, err
	}
	now := c.now().UTC()
	rate, _ := parseRate(resp.Header, now)
	var it searchItem
	if err := json.Unmarshal(body, &it); err != nil {
		return nil, rate, fmt.Errorf("decode github repository response: %w", err)
	}
	item := normalizeSearchItem(it)
	if item.ID != id {
		return nil, rate, fmt.Errorf("github repository id mismatch: requested %d got %d", id, item.ID)
	}
	return &item, rate, nil
}