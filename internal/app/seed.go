package app

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"openatlas/internal/database"
	"openatlas/internal/model"
)

// seedGZ is the built-in catalog snapshot captured from the public GitHub Search API.
//
//go:embed seed/catalog.json.gz
var seedGZ []byte

type SeedQuery struct {
	ID     string `json:"id"`
	Domain string `json:"domain"`
	Query  string `json:"query"`
}

type SeedDomainStat struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Category  string `json:"category"`
	MinStars  int    `json:"min_stars"`
	Queries   int    `json:"queries"`
	Repos     int    `json:"repos"`
	Categories map[string]int `json:"categories,omitempty"`
}

type SeedFile struct {
	Version          int              `json:"version"`
	GeneratedAt      string           `json:"generated_at"`
	DomainQueriesVer string           `json:"domain_queries_version,omitempty"`
	Queries          []string         `json:"queries"`
	DomainQueries    []SeedQuery      `json:"domain_queries,omitempty"`
	Domains          []SeedDomainStat `json:"domains,omitempty"`
	Repos            []model.RawRepo  `json:"repos"`
}

// DecodeSeed parses the embedded (or given) gzip-compressed seed catalog.
func DecodeSeed(gz []byte) (*SeedFile, error) {
	if len(gz) == 0 {
		return nil, errors.New("seed data is empty")
	}
	zr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		return nil, fmt.Errorf("open seed gzip: %w", err)
	}
	defer zr.Close()
	raw, err := io.ReadAll(io.LimitReader(zr, 64<<20))
	if err != nil {
		return nil, fmt.Errorf("read seed: %w", err)
	}
	var sf SeedFile
	if err := json.Unmarshal(raw, &sf); err != nil {
		return nil, fmt.Errorf("decode seed json: %w", err)
	}
	if sf.Version != 1 {
		return nil, fmt.Errorf("unsupported seed version %d", sf.Version)
	}
	return &sf, nil
}

// SeedInfo returns metadata about the built-in snapshot (count is decoded lazily).
func SeedInfo() (repos int, generatedAt string, err error) {
	sf, err := DecodeSeed(seedGZ)
	if err != nil {
		return 0, "", err
	}
	return len(sf.Repos), sf.GeneratedAt, nil
}

// BootstrapSeed loads the built-in catalog only when the database has no repositories.
// It returns the number of repositories inserted (0 if the DB already had data).
func BootstrapSeed(store *database.Store) (int, error) {
	total, _, err := store.CountRepos()
	if err != nil {
		return 0, err
	}
	if total > 0 {
		return 0, nil
	}
	sf, err := DecodeSeed(seedGZ)
	if err != nil {
		return 0, err
	}
	if len(sf.Repos) == 0 {
		return 0, nil
	}
	inserted, _, err := store.InsertReposBatch(sf.Repos)
	if err != nil {
		return 0, err
	}
	if inserted > 0 && sf.GeneratedAt != "" {
		_ = store.SetSeedGeneratedAt(sf.GeneratedAt)
	}
	// Refresh planner statistics after the one-time bulk insert so the partial
	// covering indexes are used from the very first request.
	_ = store.Analyze()
	return inserted, nil
}