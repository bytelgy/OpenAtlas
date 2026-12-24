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
	"strings"
	"time"

	"openatlas/internal/app"
	"openatlas/internal/collector"
	"openatlas/internal/github"
	"openatlas/internal/model"
)

func main() {
	out := flag.String("out", "internal/app/seed/catalog.json.gz", "output gzip path")
	minInterval := flag.Duration("min-interval", 0, "override minimum interval between requests (tests/debug)")
	maxQueries := flag.Int("max-queries", 0, "limit queries (0 = all)")
	flag.Parse()

	client := github.NewClient(strings.TrimSpace(os.Getenv("GITHUB_TOKEN")))
	if *minInterval > 0 {
		client.MinInterval = *minInterval
	}
	queries := github.DefaultQueries()
	if *maxQueries > 0 && *maxQueries < len(queries) {
		queries = queries[:*maxQueries]
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()

	seen := map[int64]bool{}
	var repos []model.RawRepo
	var usedQueries []string
	fetchedAt := time.Now().UTC().Format(time.RFC3339)
	failed := 0
	for i, sq := range queries {
		var resp *github.SearchResponse
		var err error
		for attempt := 0; attempt < 4; attempt++ {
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
				fmt.Fprintf(os.Stderr, "[%02d/%02d] %s rate limited; waiting %s\n", i+1, len(queries), sq.ID, wait.Round(time.Second))
				time.Sleep(wait + 2*time.Second)
				continue
			}
			break
		}
		if err != nil {
			failed++
			fmt.Fprintf(os.Stderr, "[%02d/%02d] %s FAILED: %v\n", i+1, len(queries), sq.ID, err)
			continue
		}
		added := 0
		for _, it := range resp.Items {
			if seen[it.ID] {
				continue
			}
			raw, ok := collector.ToRawRepo(it, fetchedAt)
			if !ok {
				continue
			}
			seen[it.ID] = true
			repos = append(repos, raw)
			added++
		}
		usedQueries = append(usedQueries, sq.Query)
		fmt.Fprintf(os.Stderr, "[%02d/%02d] %s total=%d got=%d new=%d (rate remaining=%d)\n", i+1, len(queries), sq.ID, resp.TotalCount, len(resp.Items), added, resp.Rate.Remaining)
	}

	sf := app.SeedFile{Version: 1, GeneratedAt: fetchedAt, Queries: usedQueries, Repos: repos}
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
	if len(repos) == 0 {
		os.Exit(2)
	}
}