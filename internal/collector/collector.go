package collector

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"openatlas/internal/database"
	"openatlas/internal/github"
	"openatlas/internal/model"
)

// Options tunes a collector run. Zero values use production defaults.
type Options struct {
	Queries           []github.SearchQuery
	MaxRepos          int
	DBSoftLimit       int64 // main .db+WAL bytes (soft target)
	TotalBudget       int64 // total data-directory budget (default 1 GiB)
	DataDir           string
	BackupDir         string
	BackupKeep        int
	SyncKeep          int
	MaxRateRetry      int
	MaxOtherRetry     int
	MaxRateWait       time.Duration // if upstream asks to wait longer, stop and schedule next retry instead of waiting
	PerPage           int
	ReviewLimit       int           // bounded existence/metadata re-checks per sync (<=0 disables; DefaultOptions uses 12)
	ReviewStaleAfter  time.Duration // records older than this are eligible for review
	MinCategoryKeep   int
	Logger            *log.Logger
	Now               func() time.Time
	OnProgress        func(Progress)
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

// MaintenanceReport is kept as an alias for callers of earlier RC builds.
type MaintenanceReport = model.MaintenanceReport

type RunResult struct {
	Run         *model.SyncRun       `json:"run"`
	Maintenance model.MaintenanceReport `json:"maintenance"`
}

type Collector struct {
	Store  *database.Store
	Client *github.Client
	Opts   Options
}

// DefaultOptions returns production defaults shared by scheduled and manual syncs.
func DefaultOptions() Options {
	return Options{
		Queries:          github.DefaultQueries(),
		MaxRepos:         database.DefaultMaxRepos,
		DBSoftLimit:      database.DefaultDBSoftLimitBytes,
		TotalBudget:      database.DefaultTotalBudgetBytes,
		BackupKeep:       database.DefaultBackupKeep,
		SyncKeep:         database.DefaultSyncKeep,
		MaxRateRetry:     3,
		MaxOtherRetry:    1,
		MaxRateWait:      15 * time.Minute,
		PerPage:          100,
		ReviewLimit:      12,
		ReviewStaleAfter: 7 * 24 * time.Hour,
		MinCategoryKeep:  database.DefaultCategoryKeep,
	}
}

func (c *Collector) logger() *log.Logger {
	if c.Opts.Logger != nil {
		return c.Opts.Logger
	}
	return log.Default()
}

func (c *Collector) now() time.Time {
	if c.Opts.Now != nil {
		return c.Opts.Now()
	}
	return time.Now()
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

// ValidGitHubURL enforces that displayed/opened links are exactly
// https://github.com/<owner>/<repo>.
func ValidGitHubURL(raw string) bool { return model.ValidGitHubURL(raw) }

// ToRawRepo normalizes one GitHub API item. It requires a safe owner/repo full name
// and an html_url that exactly matches that same repository; the URL is rebuilt
// canonically so the card link and repository identity can never diverge.
func ToRawRepo(it github.SearchItem, fetchedAt string) (model.RawRepo, bool) {
	fullName := strings.TrimSpace(it.FullName)
	owner, name, ok := model.SplitFullName(fullName)
	if it.ID <= 0 || !ok {
		return model.RawRepo{}, false
	}
	fullName = owner + "/" + name
	if !model.ValidGitHubURLForRepo(it.HTMLURL, fullName) {
		return model.RawRepo{}, false
	}
	topics := make([]string, 0, 20)
	seenTopics := map[string]bool{}
	for _, t := range it.Topics {
		if len(topics) >= 20 {
			break
		}
		t = strings.ToLower(truncateRunes(strings.TrimPrefix(strings.TrimSpace(t), "#"), 35))
		if t == "" || seenTopics[t] {
			continue
		}
		seenTopics[t] = true
		topics = append(topics, t)
	}
	stars := it.Stars
	if stars < 0 {
		stars = 0
	}
	canonical, _ := model.CanonicalGitHubURL(fullName)
	return model.RawRepo{
		ID:            it.ID,
		FullName:      fullName,
		Owner:         owner,
		Name:          name,
		Description:   truncateRunes(sanitizeText(it.Description), 600),
		HTMLURL:       canonical,
		Language:      truncateRunes(sanitizeText(it.Language), 50),
		Topics:        topics,
		Stars:         stars,
		Forks:         maxInt64(it.Forks, 0),
		OpenIssues:    maxInt64(it.OpenIssues, 0),
		License:       truncateRunes(sanitizeText(it.License), 64),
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

func (c *Collector) normalizeOptions() Options {
	opts := c.Opts
	def := DefaultOptions()
	if len(opts.Queries) == 0 {
		opts.Queries = def.Queries
	}
	if opts.MaxRepos <= 0 {
		opts.MaxRepos = def.MaxRepos
	}
	if opts.TotalBudget <= 0 {
		opts.TotalBudget = def.TotalBudget
	}
	if opts.DBSoftLimit <= 0 {
		opts.DBSoftLimit = def.DBSoftLimit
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
	if opts.MaxRateWait <= 0 {
		opts.MaxRateWait = def.MaxRateWait
	}
	if opts.ReviewStaleAfter <= 0 {
		opts.ReviewStaleAfter = def.ReviewStaleAfter
	}
	if opts.MinCategoryKeep == 0 {
		opts.MinCategoryKeep = def.MinCategoryKeep
	}
	if opts.MinCategoryKeep < 0 {
		opts.MinCategoryKeep = 0
	}
	if opts.DataDir == "" {
		opts.DataDir = filepath.Dir(c.Store.Path())
	}
	if opts.BackupDir == "" {
		opts.BackupDir = filepath.Join(opts.DataDir, "backups")
	}
	return opts
}

// Run executes one full sync: all configured queries continue even when one query
// fails, search responses marked incomplete_results are reported as partial, a
// bounded review rotation re-checks favorites/stale records, then mandatory
// maintenance runs BEFORE the final run status is recorded.
func (c *Collector) Run(ctx context.Context, trigger string) (*RunResult, error) {
	if c.Store == nil || c.Client == nil {
		return nil, errors.New("collector requires store and github client")
	}
	opts := c.normalizeOptions()
	logger := c.logger()
	if blocked, reason, err := c.Store.StorageBlocked(); err != nil {
		return nil, err
	} else if blocked {
		return nil, fmt.Errorf("%w: %s", database.ErrStorageBlocked, reason)
	}

	started := c.now().UTC()
	runID, err := c.Store.StartSyncRun(trigger, len(opts.Queries), started)
	if err != nil {
		return nil, fmt.Errorf("start sync run: %w", err)
	}
	requests, seen, upserted, created := 0, 0, 0, 0
	done, failed, incomplete := 0, 0, 0
	reviewChecked, reviewInvalidated, reviewErrors := 0, 0, 0
	fetchedAt := started.Format(time.RFC3339)
	var errMsgs []string
	var failedIDs, incompleteIDs []string
	var explicitRetry time.Time

	c.progress(Progress{RunID: runID, QueriesTotal: len(opts.Queries), Message: "sync started"})

	storageStopped := false
	for qi, sq := range opts.Queries {
		if ctx.Err() != nil {
			errMsgs = append(errMsgs, "canceled: "+ctx.Err().Error())
			break
		}
		rateRetries, otherRetries := 0, 0
		var resp *github.SearchResponse
		var queryErr error
	queryLoop:
		for {
			if err := ctx.Err(); err != nil {
				queryErr = err
				break
			}
			requests++
			r, err := c.Client.SearchRepositories(ctx, sq.Query, 1, opts.PerPage)
			if err == nil {
				resp = r
				break
			}
			if ctx.Err() != nil {
				queryErr = ctx.Err()
				break
			}
			var apiErr *github.APIError
			if errors.As(err, &apiErr) && apiErr.RateLimited {
				wait := apiErr.RetryAfter
				if wait <= 0 {
					wait = 60 * time.Second
				}
				if apiErr.ResetKnown && !apiErr.ResetAt.IsZero() {
					if d := apiErr.ResetAt.Sub(c.now()); d > wait {
						wait = d
					}
				}
				if wait > opts.MaxRateWait {
					next := c.now().Add(wait)
					if explicitRetry.IsZero() || next.Before(explicitRetry) {
						explicitRetry = next
					}
					queryErr = fmt.Errorf("rate limited; upstream asked to wait %s (next retry after %s)", wait.Round(time.Second), next.UTC().Format(time.RFC3339))
					break queryLoop
				}
				if rateRetries >= opts.MaxRateRetry {
					next := c.now().Add(wait)
					if explicitRetry.IsZero() || next.Before(explicitRetry) {
						explicitRetry = next
					}
					queryErr = fmt.Errorf("rate limited after %d retries: %w", rateRetries, err)
					break queryLoop
				}
				rateRetries++
				logger.Printf("sync: rate limited on query %s, waiting exactly %s (retry %d/%d)", sq.ID, wait.Round(time.Second), rateRetries, opts.MaxRateRetry)
				c.progress(Progress{RunID: runID, QueriesTotal: len(opts.Queries), QueriesDone: done, Requests: requests, Seen: seen, Upserted: upserted, Created: created, Message: fmt.Sprintf("rate limited on %s; waiting %s", sq.ID, wait.Round(time.Second))})
				if serr := c.sleep(ctx, wait); serr != nil {
					queryErr = serr
					break queryLoop
				}
				continue
			}
			if !errors.As(err, &apiErr) && otherRetries < opts.MaxOtherRetry {
				otherRetries++
				logger.Printf("sync: transient error on query %s: %v (retry %d/%d)", sq.ID, err, otherRetries, opts.MaxOtherRetry)
				if serr := c.sleep(ctx, 2*time.Second); serr != nil {
					queryErr = serr
					break queryLoop
				}
				continue
			}
			queryErr = err
			break queryLoop
		}
		if queryErr != nil {
			failed++
			failedIDs = append(failedIDs, sq.ID)
			msg := fmt.Sprintf("query %s: %v", sq.ID, queryErr)
			errMsgs = append(errMsgs, msg)
			logger.Printf("sync: %s (continuing with remaining queries)", msg)
			c.progress(Progress{RunID: runID, QueriesTotal: len(opts.Queries), QueriesDone: done, Requests: requests, Seen: seen, Upserted: upserted, Created: created, Message: fmt.Sprintf("query %s failed; continuing", sq.ID)})
			continue
		}
		if resp.IncompleteResults {
			incomplete++
			incompleteIDs = append(incompleteIDs, sq.ID)
			errMsgs = append(errMsgs, fmt.Sprintf("query %s: GitHub returned incomplete_results=true", sq.ID))
			logger.Printf("sync: query %s returned incomplete_results=true", sq.ID)
		}
		raws := make([]model.RawRepo, 0, len(resp.Items))
		for _, it := range resp.Items {
			if raw, ok := ToRawRepo(it, fetchedAt); ok {
				raws = append(raws, raw)
			}
		}
		seen += len(resp.Items)
		u, cr, uerr := c.Store.UpsertRepos(raws)
		if uerr != nil {
			failed++
			failedIDs = append(failedIDs, sq.ID)
			msg := fmt.Sprintf("store query %s: %v", sq.ID, uerr)
			errMsgs = append(errMsgs, msg)
			logger.Printf("sync: %s", msg)
			// A local store error may affect all later writes; stop instead of hammering.
			storageStopped = true
			_ = c.Store.UpdateSyncRun(runID, done, requests, seen, upserted, created)
			break
		}
		done++
		upserted += u
		created += cr
		_ = c.Store.UpdateSyncRun(runID, done, requests, seen, upserted, created)
		c.progress(Progress{RunID: runID, QueriesTotal: len(opts.Queries), QueriesDone: done, Requests: requests, Seen: seen, Upserted: upserted, Created: created, Message: fmt.Sprintf("completed %s (%d items)", sq.ID, len(resp.Items))})
		// Mid-run guard: stop collecting if writes approach/pass the budget and
		// pre-maintenance cannot bring usage back under control.
		usage, uerr := c.Store.DataUsage(opts.DataDir)
		if uerr == nil && (usage.Total > opts.TotalBudget*9/10 || usage.DB > opts.DBSoftLimit) {
			if qi < len(opts.Queries)-1 {
				rep, merr := c.Store.Maintain(database.MaintainOptions{
					DataDir: opts.DataDir, MaxRepos: opts.MaxRepos, TotalBudget: opts.TotalBudget,
					DBSoftLimit: opts.DBSoftLimit, BackupDir: opts.BackupDir, BackupKeep: opts.BackupKeep,
					SyncKeep: opts.SyncKeep, MinCategoryKeep: opts.MinCategoryKeep, RunBackup: false, RunOptimize: false,
				})
				if merr != nil || rep.Blocked {
					storageStopped = true
					msg := "storage guard stopped remaining queries"
					if merr != nil {
						msg += ": " + merr.Error()
					} else {
						msg += ": " + rep.BlockReason
					}
					errMsgs = append(errMsgs, msg)
					logger.Printf("sync: %s", msg)
					break
				}
			}
		}
	}

	// Bounded lightweight review rotation: favorites and stale records, bounded by
	// ReviewLimit and per-record GET /repositories/{id}. Network errors never delete.
	reviewDeferred := 0
	totalEligible := int64(0)
	if ctx.Err() == nil && opts.ReviewLimit != 0 && !storageStopped {
		limit := opts.ReviewLimit
		if limit < 0 {
			limit = 0
		}
		if limit > 0 {
			now := c.now().UTC()
			cutoff := now.Add(-opts.ReviewStaleAfter).Format(time.RFC3339)
			favTotal, staleTotal, cerr := c.Store.CountReviewCandidates(cutoff)
			if cerr == nil {
				totalEligible = favTotal + staleTotal
			}
			favs, _ := c.Store.ListReviewCandidates(cutoff, true, limit)
			stales, _ := c.Store.ListReviewCandidates(cutoff, false, limit)
			favQuota := limit / 2
			if favQuota < 1 {
				favQuota = 1
			}
			var selected []database.ReviewCandidate
			used := map[int64]bool{}
			addCand := func(list []database.ReviewCandidate, n int) {
				for _, cd := range list {
					if n <= 0 || len(selected) >= limit {
						return
					}
					if used[cd.ID] {
						continue
					}
					used[cd.ID] = true
					selected = append(selected, cd)
					n--
				}
			}
			addCand(favs, favQuota)
			addCand(stales, limit-len(selected))
			addCand(favs, limit-len(selected))
			addCand(stales, limit-len(selected))
			coreDeferred := false
			for _, cand := range selected {
				if ctx.Err() != nil || coreDeferred {
					break
				}
				requests++
				item, _, rerr := c.Client.GetRepositoryByID(ctx, cand.ID)
				if rerr != nil {
					var apiErr *github.APIError
					if errors.As(rerr, &apiErr) {
						if apiErr.StatusCode == 404 || apiErr.StatusCode == 410 {
							kept, merr := c.Store.MarkRepoInvalid(cand.ID, now.Format(time.RFC3339))
							if merr != nil {
								reviewErrors++
								errMsgs = append(errMsgs, fmt.Sprintf("review mark invalid %d: %v", cand.ID, merr))
								continue
							}
							reviewChecked++
							reviewInvalidated++
							if kept {
								logger.Printf("sync review: %s (%d) confirmed unavailable; favorite kept and marked invalidated", cand.FullName, cand.ID)
							} else {
								logger.Printf("sync review: %s (%d) confirmed unavailable; non-favorite removed", cand.FullName, cand.ID)
							}
							continue
						}
						if apiErr.RateLimited {
							// Core API budget exhausted: stop this rotation; records stay untouched.
							coreDeferred = true
							logger.Printf("sync review: core rate limited; deferring remaining reviews")
							break
						}
					}
					// Transient/network/5xx error: never delete; record attempt so the
					// rotation moves on instead of starving later records.
					reviewErrors++
					errMsgs = append(errMsgs, fmt.Sprintf("review %s: %v", cand.FullName, rerr))
					_ = c.Store.MarkRepoReviewAttempt(cand.ID, now.Format(time.RFC3339))
					continue
				}
				raw, ok := ToRawRepo(*item, now.Format(time.RFC3339))
				if !ok {
					reviewErrors++
					errMsgs = append(errMsgs, fmt.Sprintf("review %s: invalid/non-canonical github payload", cand.FullName))
					_ = c.Store.MarkRepoReviewAttempt(cand.ID, now.Format(time.RFC3339))
					continue
				}
				if _, _, uerr := c.Store.UpsertRepos([]model.RawRepo{raw}); uerr != nil {
					reviewErrors++
					errMsgs = append(errMsgs, fmt.Sprintf("review %s: %v", cand.FullName, uerr))
					_ = c.Store.MarkRepoReviewAttempt(cand.ID, now.Format(time.RFC3339))
					continue
				}
				reviewChecked++
			}
			if totalEligible > int64(reviewChecked) {
				reviewDeferred = int(totalEligible) - reviewChecked
			}
		}
	}

	// Mandatory maintenance BEFORE final status: maintenance failure/warning or a
	// storage guard trip downgrades the run from success to partial/blocked-honest.
	maint, maintErr := c.Store.Maintain(database.MaintainOptions{
		DataDir: opts.DataDir, MaxRepos: opts.MaxRepos, TotalBudget: opts.TotalBudget,
		DBSoftLimit: opts.DBSoftLimit, BackupDir: opts.BackupDir, BackupKeep: opts.BackupKeep,
		SyncKeep: opts.SyncKeep, MinCategoryKeep: opts.MinCategoryKeep,
		RunBackup: true, RunOptimize: true,
	})
	if maintErr != nil {
		errMsgs = append(errMsgs, "maintenance: "+maintErr.Error())
	}

	status := "success"
	if done == 0 && (failed > 0 || len(errMsgs) > 0) {
		status = "failed"
	} else if failed > 0 || incomplete > 0 || reviewErrors > 0 || storageStopped {
		status = "partial"
	}
	if maintErr != nil {
		if status == "success" {
			status = "partial"
		}
	} else if maint.Status != "ok" {
		if status == "success" {
			status = "partial"
		}
		detail := maint.BlockReason
		if detail == "" && len(maint.Errors) > 0 {
			detail = strings.Join(maint.Errors, "; ")
		}
		if detail == "" {
			detail = maint.BackupSkipped
		}
		errMsgs = append(errMsgs, "maintenance "+maint.Status+": "+detail)
	}
	nextRetryAt := ""
	if status != "success" {
		retry := c.now().UTC().Add(30 * time.Minute)
		if !explicitRetry.IsZero() && explicitRetry.After(c.now()) {
			retry = explicitRetry
		}
		nextRetryAt = retry.Format(time.RFC3339)
	}
	errorMessage := ""
	if len(errMsgs) > 0 {
		if len(failedIDs) > 0 {
			errMsgs = append([]string{fmt.Sprintf("failed_queries=%d (%s)", failed, strings.Join(failedIDs, ","))}, errMsgs...)
		}
		if len(incompleteIDs) > 0 {
			errMsgs = append([]string{fmt.Sprintf("incomplete_queries=%d (%s)", incomplete, strings.Join(incompleteIDs, ","))}, errMsgs...)
		}
		errorMessage = truncateRunes(strings.Join(errMsgs, "; "), 500)
	}
	finished := c.now().UTC()
	maintJSON := ""
	if b, e := json.Marshal(maint); e == nil {
		maintJSON = string(b)
	}
	if err := c.Store.FinishSyncRunFull(runID, database.SyncFinish{
		Status: status, ErrorMessage: errorMessage, NextRetryAt: nextRetryAt, FinishedAt: finished,
		QueriesDone: done, QueriesFailed: failed, QueriesIncomplete: incomplete,
		Requests: requests, ReposSeen: seen, ReposUpserted: upserted, ReposNew: created,
		ReviewChecked: reviewChecked, ReviewInvalidated: reviewInvalidated, ReviewDeferred: reviewDeferred,
		MaintenanceJSON: maintJSON,
	}); err != nil {
		return nil, fmt.Errorf("finish sync run: %w", err)
	}
	run, _ := c.Store.GetSyncRun(runID)
	res := &RunResult{Run: run, Maintenance: maint}
	logger.Printf("sync finished: run=%d status=%s queries=%d/%d failed=%d incomplete=%d reviewed=%d invalidated=%d maintenance=%s seen=%d upserted=%d new=%d",
		runID, status, done, len(opts.Queries), failed, incomplete, reviewChecked, reviewInvalidated, maint.Status, seen, upserted, created)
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