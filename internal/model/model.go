package model

// Repo is the normalized GitHub repository stored by OpenAtlas.
type Repo struct {
	ID             int64    `json:"id"`
	FullName       string   `json:"full_name"`
	Owner          string   `json:"owner"`
	Name           string   `json:"name"`
	Description    string   `json:"description"`
	HTMLURL        string   `json:"html_url"`
	Language       string   `json:"language"`
	Topics         []string `json:"topics"`
	Category       string   `json:"category"`
	CategoryLabel  string   `json:"category_label"`
	ResourceType   string   `json:"resource_type"`
	ResourceLabel  string   `json:"resource_type_label"`
	Stars          int64    `json:"stars"`
	Forks          int64    `json:"forks"`
	OpenIssues     int64    `json:"open_issues"`
	License        string   `json:"license"`
	Archived       bool     `json:"archived"`
	IsFork         bool     `json:"is_fork,omitempty"`
	IsFavorite     bool     `json:"is_favorite"`
	FavoriteAt     string   `json:"favorite_at,omitempty"`
	LastReviewedAt string   `json:"last_reviewed_at,omitempty"`
	InvalidatedAt  string   `json:"invalidated_at,omitempty"`
	GitHubCreated  string   `json:"github_created_at"`
	GitHubUpdated  string   `json:"github_updated_at"`
	GitHubPushed   string   `json:"github_pushed_at"`
	FetchedAt      string   `json:"fetched_at"`
}

type RawRepo struct {
	ID            int64    `json:"id"`
	FullName      string   `json:"full_name"`
	Owner         string   `json:"owner"`
	Name          string   `json:"name"`
	Description   string   `json:"description"`
	HTMLURL       string   `json:"html_url"`
	Language      string   `json:"language"`
	Topics        []string `json:"topics"`
	Stars         int64    `json:"stars"`
	Forks         int64    `json:"forks"`
	OpenIssues    int64    `json:"open_issues"`
	License       string   `json:"license"`
	Archived      bool     `json:"archived"`
	IsFork        bool     `json:"is_fork"`
	GitHubCreated string   `json:"github_created_at"`
	GitHubUpdated string   `json:"github_updated_at"`
	GitHubPushed  string   `json:"github_pushed_at"`
	FetchedAt     string   `json:"fetched_at"`
}

type SyncRun struct {
	ID               int64  `json:"id"`
	StartedAt        string `json:"started_at"`
	FinishedAt       string `json:"finished_at"`
	Status           string `json:"status"`
	Trigger          string `json:"trigger"`
	QueriesTotal     int    `json:"queries_total"`
	QueriesDone      int    `json:"queries_done"`
	QueriesFailed    int    `json:"queries_failed"`
	QueriesIncomplete int   `json:"queries_incomplete"`
	Requests         int    `json:"requests"`
	ReposSeen        int    `json:"repos_seen"`
	ReposUpserted    int    `json:"repos_upserted"`
	ReposNew         int    `json:"repos_new"`
	ReviewChecked    int    `json:"review_checked"`
	ReviewInvalidated int   `json:"review_invalidated"`
	ReviewDeferred   int    `json:"review_deferred"`
	ErrorMessage     string `json:"error_message"`
	NextRetryAt      string `json:"next_retry_at,omitempty"`
	MaintenanceJSON  string `json:"maintenance_json,omitempty"`
}

type FacetValue struct {
	Value string `json:"value"`
	Label string `json:"label,omitempty"`
	Count int64  `json:"count"`
}

// MaintenanceReport is the honest outcome of one maintenance/budget-enforcement pass.
type MaintenanceReport struct {
	At                    string   `json:"at"`
	Status                string   `json:"status"` // ok | warning | blocked
	Blocked               bool     `json:"blocked"`
	BlockReason           string   `json:"block_reason,omitempty"`
	SyncRunsPruned        int64    `json:"sync_runs_pruned"`
	ReposTrimmed          int64    `json:"repos_trimmed"`
	ReposRemaining        int64    `json:"repos_remaining"`
	MaxRepos              int      `json:"max_repos"`
	Favorites             int64    `json:"favorites"`
	SoftLimitRemoved      int64    `json:"soft_limit_removed"`
	Vacuumed              bool     `json:"vacuumed"`
	VacuumSkipped         string   `json:"vacuum_skipped,omitempty"`
	BackupFile            string   `json:"backup_file,omitempty"`
	BackupError           string   `json:"backup_error,omitempty"`
	BackupSkipped         string   `json:"backup_skipped,omitempty"`
	BackupsRemoved        int64    `json:"backups_removed"`
	BackupRemoveErrors    []string `json:"backup_remove_errors,omitempty"`
	TotalBytesBefore      int64    `json:"total_bytes_before"`
	TotalBytesAfter       int64    `json:"total_bytes_after"`
	DBBytesBefore         int64    `json:"db_bytes_before"`
	DBBytesAfter          int64    `json:"db_bytes_after"`
	BudgetBytes           int64    `json:"budget_bytes"`
	DBSoftLimitBytes      int64    `json:"db_soft_limit_bytes"`
	FTSStale              int      `json:"fts_stale"`
	Integrity             string   `json:"integrity,omitempty"`
	Notes                 []string `json:"notes,omitempty"`
	Errors                []string `json:"errors,omitempty"`
}

// StorageStatus is the total application data footprint exposed to the UI and API.
type StorageStatus struct {
	TotalBytes      int64              `json:"total_bytes"`
	BudgetBytes     int64              `json:"budget_bytes"`
	DBBytes         int64              `json:"db_bytes"`
	DBMainBytes     int64              `json:"db_main_bytes"`
	BackupsBytes    int64              `json:"backups_bytes"`
	LogsBytes       int64              `json:"logs_bytes"`
	OtherBytes      int64              `json:"other_bytes"`
	DBSoftLimit     int64              `json:"db_soft_limit_bytes"`
	MaxRepos        int                `json:"max_repos"`
	Blocked         bool               `json:"blocked"`
	BlockReason     string             `json:"block_reason,omitempty"`
	LastMaintenance *MaintenanceReport `json:"last_maintenance,omitempty"`
}

type Meta struct {
	Version         string       `json:"version"`
	Mode            string       `json:"mode"`
	TotalRepos      int64        `json:"total_repos"`
	FavoriteCount   int64        `json:"favorite_count"`
	DBBytes         int64        `json:"db_bytes"`
	DBSoftLimit     int64        `json:"db_soft_limit_bytes"`
	MaxRepos        int          `json:"max_repos"`
	Categories      []FacetValue `json:"categories"`
	ResourceTypes   []FacetValue `json:"resource_types"`
	Languages       []FacetValue `json:"languages"`
	Licenses        []FacetValue `json:"licenses"`
	LastSync        *SyncRun     `json:"last_sync"`
	LastSuccess     *SyncRun     `json:"last_success"`
	SeedGeneratedAt string       `json:"seed_generated_at,omitempty"`
	Storage         StorageStatus `json:"storage"`
	SyncRunning     bool         `json:"sync_running"`
	MaintenanceRunning bool      `json:"maintenance_running"`
	Features        MetaFeatures `json:"features"`
	ServerTime      string       `json:"server_time"`
}

type MetaFeatures struct {
	LocalShutdown bool `json:"local_shutdown"`
	CanSync       bool `json:"can_sync"`
}

type ListQuery struct {
	Q            string `json:"q"`
	Category     string `json:"category"`
	ResourceType string `json:"resource_type"`
	Language     string `json:"language"`
	License      string `json:"license"`
	MinStars     int64  `json:"min_stars"`
	UpdatedDays  int    `json:"updated_days"`
	Archived     string `json:"archived"`
	Fork         string `json:"fork"`
	Favorite     bool   `json:"favorite"`
	Sort         string `json:"sort"`
	Page         int    `json:"-"`
	PageSize     int    `json:"-"`
}

type RepoList struct {
	Items      []Repo    `json:"items"`
	Total      int64     `json:"total"`
	Page       int       `json:"page"`
	PageSize   int       `json:"page_size"`
	TotalPages int64     `json:"total_pages"`
	Query      ListQuery `json:"query"`
}