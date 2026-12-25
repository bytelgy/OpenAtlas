// Command seedgen fetches the built-in OpenAtlas catalog snapshot from the public GitHub
// Search API and writes the gzip-compressed seed embedded into the binary.
//
// Usage:
//
//	go run ./scripts/seedgen --out internal/app/seed/catalog.json.gz
//
// Set GITHUB_TOKEN to raise the Search rate limit from 10/min to 30/min.
package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"openatlas/internal/app"
	"openatlas/internal/classifier"
	"openatlas/internal/collector"
	"openatlas/internal/github"
	"openatlas/internal/model"
)

func main() {
	out := flag.String("out", "internal/app/seed/catalog.json.gz", "output gzip path")
	minInterval := flag.Duration("min-interval", 0, "override minimum interval between requests (tests/debug)")
	maxQueries := flag.Int("max-queries", 0, "limit queries (0 = all)")
	minDomainRepos := flag.Int("min-domain-repos", 10, "fail if any domain yields fewer distinct repos")
	flag.Parse()

	client := github.NewClient(strings.TrimSpace(os.Getenv("GITHUB_TOKEN")))
	if *minInterval > 0 {
		client.MinInterval = *minInterval
	}
	var queries []github.SearchQuery
	queryDomain := map[string]string{}
	for _, d := range github.Domains {
		for _, q := range d.Queries {
			queries = append(queries, q)
			queryDomain[q.ID] = d.ID
		}
	}
	if *maxQueries > 0 && *maxQueries < len(queries) {
		queries = queries[:*maxQueries]
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Minute)
	defer cancel()

	seen := map[int64]bool{}
	domainRepos := map[string]map[int64]bool{}
	var repos []model.RawRepo
	var usedQueries []string
	var domainQueries []app.SeedQuery
	fetchedAt := time.Now().UTC().Format(time.RFC3339)
	failed := 0
	for i, sq := range queries {
		domainID := queryDomain[sq.ID]
		var resp *github.SearchResponse
		var err error
		for attempt := 0; attempt < 6; attempt++ {
			resp, err = client.SearchRepositories(ctx, sq.Query, 1, 100)
			if err == nil {
				break
			}
			var apiErr *github.APIError
			if errors.As(err, &apiErr) && apiErr.RateLimited {
				wait := apiErr.RetryAfter
				if wait <= 0 {
					wait = 60 * time.Second
				}
				wait += 1500 * time.Millisecond
				fmt.Fprintf(os.Stderr, "[%02d/%02d] %s rate limited; waiting %s\n", i+1, len(queries), sq.ID, wait.Round(time.Second))
				select {
				case <-ctx.Done():
					err = ctx.Err()
				case <-time.After(wait):
					continue
				}
				break
			}
			break
		}
		if err != nil {
			failed++
			fmt.Fprintf(os.Stderr, "[%02d/%02d] %s FAILED: %v\n", i+1, len(queries), sq.ID, err)
			continue
		}
		added := 0
		if domainRepos[domainID] == nil {
			domainRepos[domainID] = map[int64]bool{}
		}
		for _, it := range resp.Items {
			if seen[it.ID] {
				continue
			}
			raw, ok := collector.ToRawRepo(it, fetchedAt)
			if !ok {
				continue
			}
			seen[it.ID] = true
			domainRepos[domainID][it.ID] = true
			repos = append(repos, raw)
			added++
		}
		usedQueries = append(usedQueries, sq.Query)
		domainQueries = append(domainQueries, app.SeedQuery{ID: sq.ID, Domain: domainID, Query: sq.Query})
		fmt.Fprintf(os.Stderr, "[%02d/%02d] %s/%s total=%d got=%d new=%d remaining=%d\n",
			i+1, len(queries), domainID, sq.ID, resp.TotalCount, len(resp.Items), added, resp.Rate.Remaining)
	}

	// Per-domain and per-category coverage summary (computed from the generated seed itself).
	catCounts := map[string]int{}
	for _, r := range repos {
		cat, _ := classifier.Classify(r.Name, r.Topics, r.Description, r.Language)
		catCounts[cat]++
	}
	domains := make([]app.SeedDomainStat, 0, len(github.Domains))
	belowMin := []string{}
	for _, d := range github.Domains {
		n := len(domainRepos[d.ID])
		if n < *minDomainRepos && !(*maxQueries > 0) {
			belowMin = append(belowMin, fmt.Sprintf("%s=%d", d.ID, n))
		}
		domains = append(domains, app.SeedDomainStat{
			ID: d.ID, Label: d.Label, Category: d.Category, MinStars: d.MinStars,
			Queries: len(d.Queries), Repos: n,
		})
	}

	sf := app.SeedFile{
		Version: 1, GeneratedAt: fetchedAt,
		DomainQueriesVer: github.DomainQueriesVersion,
		Queries:          usedQueries,
		DomainQueries:    domainQueries,
		Domains:          domains,
		Repos:            repos,
	}
	raw, err := json.Marshal(sf)
	if err != nil {
		fmt.Fprintln(os.Stderr, "marshal seed:", err)
		os.Exit(1)
	}
	var gzBuf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&gzBuf, gzip.BestCompression)
	if err != nil {
		fmt.Fprintln(os.Stderr, "gzip:", err)
		os.Exit(1)
	}
	if _, err := zw.Write(raw); err != nil {
		fmt.Fprintln(os.Stderr, "gzip write:", err)
		os.Exit(1)
	}
	if err := zw.Close(); err != nil {
		fmt.Fprintln(os.Stderr, "gzip close:", err)
		os.Exit(1)
	}
	if err := os.MkdirAll(filepath.Dir(*out), 0o755); err != nil {
		fmt.Fprintln(os.Stderr, "mkdir:", err)
		os.Exit(1)
	}
	tmp := *out + ".tmp"
	if err := os.WriteFile(tmp, gzBuf.Bytes(), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "write:", err)
		os.Exit(1)
	}
	if err := os.Rename(tmp, *out); err != nil {
		fmt.Fprintln(os.Stderr, "rename:", err)
		os.Exit(1)
	}
	fmt.Printf("seed written: %s repos=%d queries=%d failed_queries=%d raw_json=%d gz=%d generated_at=%s\n", *out, len(repos), len(usedQueries), failed, len(raw), gzBuf.Len(), fetchedAt)
	keys := make([]string, 0, len(catCounts))
	for k := range catCounts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Printf("category %s=%d\n", k, catCounts[k])
	}
	for _, d := range domains {
		fmt.Printf("domain %s (%s) repos=%d queries=%d\n", d.ID, d.Category, d.Repos, d.Queries)
	}
	if len(repos) == 0 {
		os.Exit(2)
	}
	if len(belowMin) > 0 {
		fmt.Fprintf(os.Stderr, "domain coverage below minimum %d: %s\n", *minDomainRepos, strings.Join(belowMin, ", "))
		os.Exit(3)
	}
}