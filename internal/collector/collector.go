package collector

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"
	"unicode/utf8"

	"openatlas/internal/database"
	"openatlas/internal/github"
	"openatlas/internal/model"
)

// Options tunes a collector run. Zero values use production defaults.
type Options struct {
	Queries       []github.SearchQuery
	MaxRepos      int
	DBSoftLimit   int64 // main .db bytes
	BackupDir     string
	BackupKeep    int
	SyncKeep      int
	MaxRateRetry  int
	MaxOtherRetry int
	PerPage       int
	Logger        *log.Logger
	OnProgress    func(Progress)
	// Sleep is an injectable wait function (defaults to a context-aware timer); used by tests.
	Sleep func(ctx context.Context, d time.Duration) error
}

type Progress struct {
	RunID        int64
	QueriesTotal int
	QueriesDone  int
	Requests     int
	Seen         int
	Upserted     int
	Created      int
	Message      string
}

type MaintenanceReport struct {
	SyncRunsPruned  int64  `json:"sync_runs_pruned"`
	ReposTrimmed    int64  `json:"repos_trimmed"`
	SoftLimitRemoved int64 `json:"soft_limit_removed"`
	Vacuumed        bool   `json:"vacuumed"`
	BackupFile      string `json:"backup_file,omitempty"`
	BackupError     string `json:"backup_error,omitempty"`
	MaintenanceNotes []string `json:"notes,omitempty"`
}

type RunResult struct {
	Run         *model.SyncRun       `json:"run"`
	Maintenance MaintenanceReport    `json:"maintenance"`
}

type Collector struct {
	Store *database.Store
	Client *github.Client
	Opts  Options
}

// DefaultOptions returns production defaults shared by scheduled and manual syncs.
func DefaultOptions() Options {
	return Options{
		Queries:       github.DefaultQueries(),
		MaxRepos:      database.DefaultMaxRepos,
		DBSoftLimit:   700 * 1024 * 1024,
		BackupKeep:    database.DefaultBackupKeep,
		SyncKeep:      database.DefaultSyncKeep,
		MaxRateRetry:  3,
		MaxOtherRetry: 1,
		PerPage:       100,
	}
}

func (c *Collector) logger() *log.Logger {
	if c.Opts.Logger != nil {
		return c.Opts.Logger
	}
	return log.Default()
}

func (c *Collector) progress(p Progress) {
	if c.Opts.OnProgress != nil {
		c.Opts.OnProgress(p)
	}
}

func (c *Collector) sleep(ctx context.Context, d time.Duration) error {
	if c.Opts.Sleep != nil {
		return c.Opts.Sleep(ctx, d)
	}
	return sleepCtx(ctx, d)
}

func truncateRunes(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return string(r[:max])
}

func sanitizeText(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r == 0 || (r < 32 && r != '\n' && r != '\t' && r != '\r') {
			continue
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

// ValidGitHubURL enforces that displayed/opened links are https://github.com/<owner>/<repo>.
func ValidGitHubURL(raw string) bool { return model.ValidGitHubURL(raw) }

func ToRawRepo(it github.SearchItem, fetchedAt string) (model.RawRepo, bool) {
	if it.ID <= 0 || strings.TrimSpace(it.FullName) == "" || !ValidGitHubURL(it.HTMLURL) {
		return model.RawRepo{}, false
	}
	owner := strings.TrimSpace(it.Owner)
	name := strings.TrimSpace(it.Name)
	if owner == "" || name == "" {
		parts := strings.SplitN(it.FullName, "/", 2)
		if len(parts) == 2 {
			if owner == "" {
				owner = parts[0]
			}
			if name == "" {
				name = parts[1]
			}
		}
	}
	topics := make([]string, 0, len(it.Topics))
	for _, t := range it.Topics {
		if len(topics) >= 20 {
			break
		}
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		topics = append(topics, truncateRunes(t, 50))
	}
	stars := it.Stars
	if stars < 0 {
		stars = 0
	}
	return model.RawRepo{
		ID:            it.ID,
		FullName:      truncateRunes(strings.TrimSpace(it.FullName), 200),
		Owner:         truncateRunes(owner, 100),
		Name:          truncateRunes(name, 100),
		Description:   truncateRunes(sanitizeText(it.Description), 2000),
		HTMLURL:       it.HTMLURL,
		Language:      truncateRunes(sanitizeText(it.Language), 60),
		Topics:        topics,
		Stars:         stars,
		Forks:         maxInt64(it.Forks, 0),
		OpenIssues:    maxInt64(it.OpenIssues, 0),
		License:       truncateRunes(sanitizeText(it.License), 100),
		Archived:      it.Archived,
		IsFork:        it.Fork,
		GitHubCreated: it.CreatedAt,
		GitHubUpdated: it.UpdatedAt,
		GitHubPushed:  it.PushedAt,
		FetchedAt:     fetchedAt,
	}, true
}

func maxInt64(v, min int64) int64 {
	if v < min {
		return min
	}
	return v
}

// Run executes one full sync: all configured queries, then mandatory maintenance.
// It never panics; every attempt is recorded in sync_runs with honest status.
func (c *Collector) Run(ctx context.Context, trigger string) (*RunResult, error) {
	if c.Store == nil || c.Client == nil {
		return nil, errors.New("collector requires store and github client")
	}
	opts := c.Opts
	def := DefaultOptions()
	if len(opts.Queries) == 0 {
		opts.Queries = def.Queries
	}
	if opts.MaxRepos <= 0 {
		opts.MaxRepos = def.MaxRepos
	}
	if opts.BackupKeep <= 0 {
		opts.BackupKeep = def.BackupKeep
	}
	if opts.SyncKeep <= 0 {
		opts.SyncKeep = def.SyncKeep
	}
	if opts.PerPage <= 0 {
		opts.PerPage = 100
	}
	if opts.MaxOtherRetry < 0 {
		opts.MaxOtherRetry = 0
	}
	logger := c.logger()

	started := time.Now()
	runID, err := c.Store.StartSyncRun(trigger, len(opts.Queries), started)
	if err != nil {
		return nil, fmt.Errorf("start sync run: %w", err)
	}
	requests, seen, upserted, created, done := 0, 0, 0, 0, 0
	var lastErr error
	fetchedAt := started.UTC().Format(time.RFC3339)

	c.progress(Progress{RunID: runID, QueriesTotal: len(opts.Queries), Message: "sync started"})

	for _, sq := range opts.Queries {
		if ctx.Err() != nil {
			lastErr = ctx.Err()
			break
		}
		rateRetries, otherRetries := 0, 0
		var resp *github.SearchResponse
		for {
			requests++
			// Check cancellation before each attempt so shutdown never hangs on HTTP.
			if err := ctx.Err(); err != nil {
				lastErr = err
				break
			}
			r, err := c.Client.SearchRepositories(ctx, sq.Query, 1, opts.PerPage)
			if err == nil {
				resp = r
				break
			}
			if ctx.Err() != nil {
				lastErr = ctx.Err()
				break
			}
			var apiErr *github.APIError
			if errors.As(err, &apiErr) && apiErr.RateLimited && rateRetries < opts.MaxRateRetry {
				rateRetries++
				wait := apiErr.RetryAfter
				if wait <= 0 {
					wait = 60 * time.Second
				}
				if wait > 90*time.Second {
					wait = 90 * time.Second
				}
				logger.Printf("sync: rate limited on query %s, waiting %s (retry %d/%d)", sq.ID, wait.Round(time.Second), rateRetries, opts.MaxRateRetry)
				c.progress(Progress{RunID: runID, QueriesTotal: len(opts.Queries), QueriesDone: done, Requests: requests, Seen: seen, Upserted: upserted, Created: created, Message: fmt.Sprintf("rate limited on %s; waiting %s", sq.ID, wait.Round(time.Second))})
				if serr := c.sleep(ctx, wait); serr != nil {
					lastErr = serr
					break
				}
				continue
			}
			if !errors.As(err, &apiErr) && otherRetries < opts.MaxOtherRetry {
				otherRetries++
				logger.Printf("sync: transient error on query %s: %v (retry %d/%d)", sq.ID, err, otherRetries, opts.MaxOtherRetry)
				if serr := c.sleep(ctx, 2*time.Second); serr != nil {
					lastErr = serr
					break
				}
				continue
			}
			lastErr = fmt.Errorf("query %s: %w", sq.ID, err)
			break
		}
		if lastErr != nil {
			break
		}

		raws := make([]model.RawRepo, 0, len(resp.Items))
		for _, it := range resp.Items {
			if raw, ok := ToRawRepo(it, fetchedAt); ok {
				raws = append(raws, raw)
			}
		}
		seen += len(resp.Items)
		u, cr, err := c.Store.UpsertRepos(raws)
		done++
		if err != nil {
			lastErr = fmt.Errorf("store query %s: %w", sq.ID, err)
			break
		}
		upserted += u
		created += cr
		_ = c.Store.UpdateSyncRun(runID, done, requests, seen, upserted, created)
		c.progress(Progress{RunID: runID, QueriesTotal: len(opts.Queries), QueriesDone: done, Requests: requests, Seen: seen, Upserted: upserted, Created: created, Message: fmt.Sprintf("completed %s (%d items)", sq.ID, len(resp.Items))})
	}

	status := "success"
	errorMessage := ""
	nextRetryAt := ""
	if lastErr != nil {
		errorMessage = truncateRunes(lastErr.Error(), 500)
		if done > 0 {
			status = "partial"
		} else {
			status = "failed"
		}
		nextRetryAt = time.Now().UTC().Add(30 * time.Minute).Format(time.RFC3339)
	}
	finished := time.Now()
	if err := c.Store.FinishSyncRun(runID, status, errorMessage, nextRetryAt, finished, done, requests, seen, upserted, created); err != nil {
		return nil, fmt.Errorf("finish sync run: %w", err)
	}

	res := &RunResult{Maintenance: MaintenanceReport{}}
	// Maintenance always runs after a sync attempt, including partial ones, so limits
	// are enforced even when the upstream API misbehaves.
	if n, err := c.Store.PruneSyncRuns(opts.SyncKeep); err == nil {
		res.Maintenance.SyncRunsPruned = n
	} else {
		res.Maintenance.MaintenanceNotes = append(res.Maintenance.MaintenanceNotes, "prune sync_runs: "+err.Error())
	}
	if n, err := c.Store.TrimToMaxRepos(opts.MaxRepos); err == nil {
		res.Maintenance.ReposTrimmed = n
	} else {
		res.Maintenance.MaintenanceNotes = append(res.Maintenance.MaintenanceNotes, "trim max repos: "+err.Error())
	}
	if opts.DBSoftLimit > 0 {
		if removed, vacuumed, err := c.Store.SoftLimitTrim(opts.DBSoftLimit); err == nil {
			res.Maintenance.SoftLimitRemoved = removed
			res.Maintenance.Vacuumed = res.Maintenance.Vacuumed || vacuumed
		} else {
			res.Maintenance.MaintenanceNotes = append(res.Maintenance.MaintenanceNotes, "soft limit trim: "+err.Error())
		}
	}
	if opts.BackupDir != "" {
		if p, err := c.Store.Backup(opts.BackupDir, opts.BackupKeep); err == nil {
			res.Maintenance.BackupFile = p
		} else {
			res.Maintenance.BackupError = err.Error()
			res.Maintenance.MaintenanceNotes = append(res.Maintenance.MaintenanceNotes, "backup: "+err.Error())
		}
	}
	if err := c.Store.Optimize(); err != nil {
		res.Maintenance.MaintenanceNotes = append(res.Maintenance.MaintenanceNotes, "optimize: "+err.Error())
	}
	if last, err := c.Store.LastSyncRun(); err == nil {
		res.Run = last
	}
	logger.Printf("sync finished: run=%d status=%s queries=%d/%d seen=%d upserted=%d new=%d", runID, status, done, len(opts.Queries), seen, upserted, created)
	return res, nil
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