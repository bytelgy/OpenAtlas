import type {
  FavoriteResponse,
  MaintenanceReport,
  Meta,
  QueryState,
  RepoListResponse,
  SessionInfo,
  SyncStatusResponse,
} from './types'

export class ApiError extends Error {
  status: number
  code: string
  retryAfter: number

  constructor(status: number, code: string, message: string, retryAfter = 0) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
    this.retryAfter = retryAfter
  }
}

let csrfToken = ''

export function setCsrfToken(token: string): void {
  csrfToken = token
}

export function getCsrfToken(): string {
  return csrfToken
}

interface RequestOptions {
  method?: string
  body?: unknown
  signal?: AbortSignal
  csrf?: boolean
}

async function request<T>(path: string, options: RequestOptions = {}): Promise<T> {
  const method = options.method ?? 'GET'
  const headers: Record<string, string> = { Accept: 'application/json' }
  if (options.body !== undefined) {
    headers['Content-Type'] = 'application/json'
  }
  if (options.csrf && csrfToken) {
    headers['X-CSRF-Token'] = csrfToken
  }
  let resp: Response
  try {
    resp = await fetch(path, {
      method,
      headers,
      body: options.body !== undefined ? JSON.stringify(options.body) : undefined,
      signal: options.signal,
      credentials: 'same-origin',
      cache: 'no-store',
      redirect: 'manual',
    })
  } catch (err) {
    if (err instanceof DOMException && err.name === 'AbortError') {
      throw err
    }
    throw new ApiError(0, 'network_error', '无法连接到 OpenAtlas 服务，请确认程序仍在运行')
  }
  if (resp.status === 204) {
    return undefined as T
  }
  let payload: unknown = null
  const text = await resp.text()
  if (text) {
    try {
      payload = JSON.parse(text)
    } catch {
      payload = null
    }
  }
  if (!resp.ok) {
    const errObj = (payload as { error?: { code?: string; message?: string } } | null)?.error
    const retryAfter = Number.parseInt(resp.headers.get('Retry-After') ?? '0', 10) || 0
    throw new ApiError(
      resp.status,
      errObj?.code ?? 'http_error',
      errObj?.message ?? `请求失败（HTTP ${resp.status}）`,
      retryAfter,
    )
  }
  return payload as T
}

export async function fetchSession(): Promise<SessionInfo | null> {
  try {
    const s = await request<SessionInfo>('/api/auth/session')
    if (s && s.authenticated) {
      setCsrfToken(s.csrf_token)
      return s
    }
    return null
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) {
      return null
    }
    throw err
  }
}

export async function login(username: string, password: string): Promise<SessionInfo> {
  const resp = await request<{
    user: string
    role: string
    mode: 'server'
    csrf_token: string
    expires_at: string
  }>('/api/auth/login', { method: 'POST', body: { username, password } })
  setCsrfToken(resp.csrf_token)
  return {
    authenticated: true,
    user: resp.user,
    role: resp.role,
    mode: resp.mode,
    csrf_token: resp.csrf_token,
    expires_at: resp.expires_at,
    version: '',
  }
}

export async function logout(): Promise<void> {
  await request<void>('/api/auth/logout', { method: 'POST', csrf: true })
  setCsrfToken('')
}

/** Probe local vs server mode without credentials: /auth/local is 401 in local mode and 404 in server mode. */
export async function probeAuthMode(): Promise<'local' | 'server'> {
  try {
    const resp = await fetch('/auth/local', { method: 'GET', credentials: 'same-origin', cache: 'no-store', redirect: 'manual' })
    if (resp.status === 404) return 'server'
    return 'local'
  } catch {
    return 'server'
  }
}

export function fetchMeta(signal?: AbortSignal): Promise<Meta> {
  return request<Meta>('/api/meta', { signal })
}

function queryToParams(q: QueryState): URLSearchParams {
  const p = new URLSearchParams()
  if (q.q.trim()) p.set('q', q.q.trim())
  if (q.category) p.set('category', q.category)
  if (q.resource_type) p.set('resource_type', q.resource_type)
  if (q.language) p.set('language', q.language)
  if (q.license) p.set('license', q.license)
  if (q.fork !== 'exclude') p.set('fork', q.fork)
  if (q.min_stars > 0) p.set('min_stars', String(q.min_stars))
  if (q.updated_days > 0) p.set('updated_days', String(q.updated_days))
  if (q.archived !== 'exclude') p.set('archived', q.archived)
  if (q.favorite) p.set('favorite', '1')
  p.set('sort', q.sort)
  p.set('page', String(q.page))
  p.set('page_size', String(q.page_size))
  return p
}

export function fetchRepos(q: QueryState, signal?: AbortSignal): Promise<RepoListResponse> {
  return request<RepoListResponse>(`/api/repos?${queryToParams(q).toString()}`, { signal })
}

export function setFavorite(id: number, favorite: boolean): Promise<FavoriteResponse> {
  return request<FavoriteResponse>(`/api/repos/${id}/favorite`, {
    method: 'PUT',
    body: { favorite },
    csrf: true,
  })
}

export function fetchSyncStatus(signal?: AbortSignal): Promise<SyncStatusResponse> {
  return request<SyncStatusResponse>('/api/sync/status', { signal })
}

export function startSync(): Promise<{ started: boolean; run_id: number; message: string }> {
  return request('/api/sync', { method: 'POST', csrf: true })
}

export function runMaintenance(): Promise<MaintenanceReport> {
  return request<MaintenanceReport>('/api/maintenance', { method: 'POST', csrf: true })
}

export function requestShutdown(): Promise<{ shutting_down: boolean }> {
  return request('/api/app/shutdown', { method: 'POST', csrf: true })
}