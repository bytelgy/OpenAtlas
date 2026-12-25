export interface Repo {
  id: number
  full_name: string
  owner: string
  name: string
  description: string
  html_url: string
  language: string
  topics: string[]
  category: string
  category_label: string
  resource_type: string
  resource_type_label: string
  stars: number
  forks: number
  open_issues: number
  license: string
  archived: boolean
  is_fork?: boolean
  is_favorite: boolean
  favorite_at?: string
  last_reviewed_at?: string
  invalidated_at?: string
  github_created_at: string
  github_updated_at: string
  github_pushed_at: string
  fetched_at: string
}

export interface FacetValue {
  value: string
  label?: string
  count: number
}

export interface SyncRun {
  id: number
  started_at: string
  finished_at: string
  status: string
  trigger: string
  queries_total: number
  queries_done: number
  queries_failed: number
  queries_incomplete: number
  requests: number
  repos_seen: number
  repos_upserted: number
  repos_new: number
  review_checked: number
  review_invalidated: number
  review_deferred: number
  error_message: string
  next_retry_at?: string
  maintenance_json?: string
}

export interface MaintenanceReport {
  at: string
  status: 'ok' | 'warning' | 'blocked' | string
  blocked: boolean
  block_reason?: string
  sync_runs_pruned: number
  repos_trimmed: number
  repos_remaining: number
  max_repos: number
  favorites: number
  soft_limit_removed: number
  vacuumed: boolean
  vacuum_skipped?: string
  backup_file?: string
  backup_error?: string
  backup_skipped?: string
  backups_removed: number
  backup_remove_errors?: string[]
  total_bytes_before: number
  total_bytes_after: number
  db_bytes_before: number
  db_bytes_after: number
  budget_bytes: number
  db_soft_limit_bytes: number
  fts_stale: number
  integrity?: string
  notes?: string[]
  errors?: string[]
}

export interface StorageStatus {
  total_bytes: number
  budget_bytes: number
  db_bytes: number
  db_main_bytes: number
  backups_bytes: number
  logs_bytes: number
  other_bytes: number
  db_soft_limit_bytes: number
  max_repos: number
  blocked: boolean
  block_reason?: string
  last_maintenance?: MaintenanceReport
}

export interface Meta {
  version: string
  mode: 'local' | 'server'
  total_repos: number
  favorite_count: number
  db_bytes: number
  db_soft_limit_bytes: number
  max_repos: number
  categories: FacetValue[]
  resource_types: FacetValue[]
  languages: FacetValue[]
  licenses: FacetValue[]
  last_sync: SyncRun | null
  last_success: SyncRun | null
  seed_generated_at?: string
  storage: StorageStatus
  sync_running: boolean
  maintenance_running: boolean
  features: { local_shutdown: boolean; can_sync: boolean }
  server_time: string
}

export interface SessionInfo {
  authenticated: boolean
  user: string
  role: string
  mode: 'local' | 'server'
  csrf_token: string
  version: string
  expires_at: string
}

export type SortKey = 'relevance' | 'stars' | 'pushed' | 'name'
export type ArchivedKey = 'exclude' | 'include' | 'only'
export type ForkKey = 'exclude' | 'include' | 'only'

export interface QueryState {
  q: string
  category: string
  resource_type: string
  language: string
  license: string
  min_stars: number
  updated_days: number
  archived: ArchivedKey
  fork: ForkKey
  favorite: boolean
  sort: SortKey
  page: number
  page_size: number
}

export interface RepoListResponse {
  items: Repo[]
  total: number
  page: number
  page_size: number
  total_pages: number
  query: Omit<QueryState, 'page' | 'page_size'>
}

export interface SyncStatusResponse {
  running: boolean
  maintenance_running: boolean
  run: SyncRun | null
  last_success: SyncRun | null
}

export interface FavoriteResponse {
  id: number
  is_favorite: boolean
  favorite_at: string
}