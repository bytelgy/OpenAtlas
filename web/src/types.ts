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
  requests: number
  repos_seen: number
  repos_upserted: number
  repos_new: number
  error_message: string
  next_retry_at?: string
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
  last_sync: SyncRun | null
  sync_running: boolean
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

export interface QueryState {
  q: string
  category: string
  resource_type: string
  language: string
  min_stars: number
  updated_days: number
  archived: ArchivedKey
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
  run: SyncRun | null
  last_success: { id: number; finished_at: string } | null
}

export interface FavoriteResponse {
  id: number
  is_favorite: boolean
  favorite_at: string
}