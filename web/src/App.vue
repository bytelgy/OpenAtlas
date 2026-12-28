<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watchEffect } from 'vue'
import RepoCard from './components/RepoCard.vue'
import LoginView from './components/LoginView.vue'
import ConfirmDialog from './components/ConfirmDialog.vue'
import {
  ApiError,
  fetchMeta,
  fetchRepos,
  fetchSession,
  fetchSyncStatus,
  logout,
  probeAuthMode,
  requestShutdown,
  runMaintenance,
  setCsrfToken,
  startSync,
  setFavorite,
} from './api'
import type { ArchivedKey, ForkKey, Meta, QueryState, Repo, SessionInfo, SortKey, SyncRun, SyncStatusResponse } from './types'
import { formatBytes, formatDateTime } from './format'
import {
  categoryText,
  errorText,
  licenseFacetText,
  locale,
  resourceTypeText,
  t,
  toggleLocale,
  type MessageKey,
} from './i18n'

type Phase = 'boot' | 'login' | 'local-token' | 'ready' | 'shutting' | 'shutdown'
type ToastType = 'info' | 'success' | 'error'
interface Toast {
  id: number
  type: ToastType
  message: string
}
interface QuickFilter {
  labelKey: MessageKey
  key: 'category' | 'resource_type'
  value: string
}

// Categories and resource types come from /api/meta (backend classifier is the
// single source of truth); these slug checks only guard URL query parameters.
const SLUG_RE = /^[a-z0-9_-]{1,32}$/
const STARS_STEPS = [0, 100, 1000, 5000, 10000]
const UPDATED_STEPS = [0, 1, 7, 30, 90, 365]
const SORT_KEYS: SortKey[] = ['relevance', 'stars', 'pushed', 'name']

const DEFAULT_QUERY: QueryState = {
  q: '',
  category: '',
  resource_type: '',
  language: '',
  license: '',
  min_stars: 0,
  updated_days: 0,
  archived: 'exclude',
  fork: 'exclude',
  favorite: false,
  sort: 'relevance',
  page: 1,
  page_size: 24,
}

const QUICK_FILTERS: QuickFilter[] = [
  { labelKey: 'quick.mcp', key: 'resource_type', value: 'mcp' },
  { labelKey: 'quick.agent', key: 'resource_type', value: 'agent' },
  { labelKey: 'quick.robotics', key: 'category', value: 'robotics' },
  { labelKey: 'quick.embedded', key: 'category', value: 'embedded' },
  { labelKey: 'quick.systems', key: 'category', value: 'systems' },
  { labelKey: 'quick.engineering', key: 'category', value: 'engineering' },
  { labelKey: 'quick.gis', key: 'category', value: 'gis' },
  { labelKey: 'quick.devtools', key: 'category', value: 'devtools' },
]

function parseQueryFromURL(): QueryState {
  const q: QueryState = { ...DEFAULT_QUERY }
  const p = new URLSearchParams(window.location.search)
  const str = (k: string): string => (p.get(k) ?? '').trim()
  const qv = str('q').slice(0, 200)
  if (qv) q.q = qv
  if (SLUG_RE.test(str('category'))) q.category = str('category')
  if (SLUG_RE.test(str('resource_type'))) q.resource_type = str('resource_type')
  q.language = str('language').slice(0, 60)
  q.license = str('license').slice(0, 64)
  const fork = str('fork')
  if (fork === 'include' || fork === 'only') q.fork = fork as ForkKey
  const stars = Number.parseInt(str('min_stars'), 10)
  if (STARS_STEPS.includes(stars)) q.min_stars = stars
  const days = Number.parseInt(str('updated_days'), 10)
  if (UPDATED_STEPS.includes(days)) q.updated_days = days
  const arch = str('archived')
  if (arch === 'include' || arch === 'only') q.archived = arch as ArchivedKey
  q.favorite = str('favorite') === '1' || str('favorite') === 'true'
  const sort = str('sort') as SortKey
  if (SORT_KEYS.includes(sort)) q.sort = sort
  const page = Number.parseInt(str('page'), 10)
  if (Number.isFinite(page) && page >= 1) q.page = page
  return q
}

const phase = ref<Phase>('boot')
const session = ref<SessionInfo | null>(null)
const meta = ref<Meta | null>(null)
const syncState = reactive<{
  running: boolean
  run: SyncRun | null
  lastSuccess: SyncRun | null
}>({ running: false, run: null, lastSuccess: null })
const maintenanceBusy = ref(false)

const query = reactive<QueryState>(parseQueryFromURL())
const searchInput = ref(query.q)
const repos = ref<Repo[]>([])
const total = ref(0)
const totalPages = ref(0)
const loading = ref(false)
const listError = ref('')
const bootError = ref('')

const confirmLogoutOpen = ref(false)
const confirmShutdownOpen = ref(false)
const shutdownBusy = ref(false)
const favPending = reactive(new Set<number>())

const toasts = ref<Toast[]>([])
let toastSeq = 0
const toastTimers = new Map<number, number>()

function addToast(type: ToastType, message: string): void {
  const id = ++toastSeq
  toasts.value.push({ id, type, message })
  const timer = window.setTimeout(() => dismissToast(id), 4200)
  toastTimers.set(id, timer)
}

function dismissToast(id: number): void {
  toasts.value = toasts.value.filter((t) => t.id !== id)
  const timer = toastTimers.get(id)
  if (timer) {
    window.clearTimeout(timer)
    toastTimers.delete(id)
  }
}

const categories = computed(() => meta.value?.categories ?? [])
const resourceTypes = computed(() => meta.value?.resource_types ?? [])
const languages = computed(() => meta.value?.languages ?? [])
const licenses = computed(() => meta.value?.licenses ?? [])

const activeFilterCount = computed(() => {
  let n = 0
  if (query.q.trim()) n++
  if (query.category) n++
  if (query.resource_type) n++
  if (query.language) n++
  if (query.license) n++
  if (query.min_stars > 0) n++
  if (query.updated_days > 0) n++
  if (query.archived !== 'exclude') n++
  if (query.fork !== 'exclude') n++
  if (query.favorite) n++
  return n
})

const summaryPrimary = computed(() => {
  if (loading.value && repos.value.length === 0) return t('results.searching')
  return t('results.total', { total: total.value.toLocaleString() })
})

const summarySecondary = computed(() => {
  if (total.value === 0 || totalPages.value === 0) return ''
  const start = (query.page - 1) * query.page_size + 1
  const end = Math.min(total.value, query.page * query.page_size)
  const base = t('results.range', { start, end, page: query.page, pages: totalPages.value })
  const q = query.q.trim()
  return q ? base + t('results.searchFor', { query: q }) : base
})

const lastSyncText = computed(() => {
  const successIso = meta.value?.last_success?.finished_at || syncState.lastSuccess?.finished_at || ''
  if (successIso) return formatDateTime(successIso)
  const seed = meta.value?.seed_generated_at || ''
  if (seed) return t('results.seedSnapshot', { date: formatDateOnly(seed) })
  return t('results.notSynced')
})

const lastAttemptText = computed(() => {
  const run = syncState.run || meta.value?.last_sync
  if (!run || run.status === 'success' || run.status === 'running' || !run.finished_at) return ''
  return t('results.lastAttempt', { date: formatDateTime(run.finished_at), status: statusLabel(run.status) })
})

function formatDateOnly(iso: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
}

const storageBlocked = computed(() => !!meta.value?.storage?.blocked)
const storageGuardText = computed(() => {
  if (locale.value === 'en') return t('storage.guardFallback')
  return meta.value?.storage?.block_reason || t('storage.guardFallback')
})

const maintenanceLabel = computed(() => {
  if (maintenanceBusy.value || meta.value?.maintenance_running) return t('header.maintenanceBusy')
  return t('header.maintenance')
})

const syncPercent = computed(() => {
  const run = syncState.run
  if (!run || !run.queries_total) return 8
  return Math.max(4, Math.min(100, Math.round((run.queries_done / run.queries_total) * 100)))
})

const syncButtonLabel = computed(() => {
  if (!syncState.running) return t('header.syncButton')
  const run = syncState.run
  if (run && run.queries_total > 0) return t('header.syncProgress', { done: run.queries_done, total: run.queries_total })
  return t('header.syncBusyShort')
})

const categoryOptions = computed(() =>
  categories.value.map((c) => ({ ...c, displayLabel: categoryText(c.value, c.label) })),
)
const resourceTypeOptions = computed(() =>
  resourceTypes.value.map((r) => ({ ...r, displayLabel: resourceTypeText(r.value, r.label) })),
)
const licenseOptions = computed(() =>
  licenses.value.map((l) => ({ ...l, displayLabel: licenseFacetText(l.value, l.label) })),
)

const pageNumbers = computed<(number | 'gap')[]>(() => {
  const tp = totalPages.value
  const cur = query.page
  if (tp <= 7) return Array.from({ length: tp }, (_, i) => i + 1)
  const wanted = new Set<number>([1, tp, cur - 1, cur, cur + 1])
  const nums = Array.from(wanted)
    .filter((n) => n >= 1 && n <= tp)
    .sort((a, b) => a - b)
  const out: (number | 'gap')[] = []
  for (let i = 0; i < nums.length; i++) {
    if (i > 0 && nums[i] - nums[i - 1] > 1) out.push('gap')
    out.push(nums[i])
  }
  return out
})

const dbUsageText = computed(() => {
  if (!meta.value) return ''
  return t('footer.dbUsage', { db: formatBytes(meta.value.db_bytes), limit: formatBytes(meta.value.db_soft_limit_bytes) })
})

let listAbort: AbortController | undefined
let listSeq = 0
let syncTimer: number | undefined
let searchTimer: number | undefined

function syncURL(): void {
  const p = new URLSearchParams()
  if (query.q.trim()) p.set('q', query.q.trim())
  if (query.category) p.set('category', query.category)
  if (query.resource_type) p.set('resource_type', query.resource_type)
  if (query.language) p.set('language', query.language)
  if (query.license) p.set('license', query.license)
  if (query.min_stars > 0) p.set('min_stars', String(query.min_stars))
  if (query.updated_days > 0) p.set('updated_days', String(query.updated_days))
  if (query.archived !== 'exclude') p.set('archived', query.archived)
  if (query.fork !== 'exclude') p.set('fork', query.fork)
  if (query.favorite) p.set('favorite', '1')
  if (query.sort !== 'relevance') p.set('sort', query.sort)
  if (query.page > 1) p.set('page', String(query.page))
  const qs = p.toString()
  const url = `${window.location.pathname}${qs ? '?' + qs : ''}`
  window.history.replaceState(null, '', url)
}

async function handleUnauthorized(): Promise<void> {
  session.value = null
  setCsrfToken('')
  stopSyncPolling()
  const mode = await probeAuthMode()
  phase.value = mode === 'server' ? 'login' : 'local-token'
}

function isAbortError(err: unknown): boolean {
  return err instanceof DOMException && err.name === 'AbortError'
}

async function loadMeta(silent = false): Promise<void> {
  try {
    const m = await fetchMeta()
    meta.value = m
    if (m.version && session.value) session.value.version = m.version
    if (m.sync_running) {
      if (!syncState.running) {
        syncState.running = true
        ensureSyncPolling()
      }
    }
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) {
      await handleUnauthorized()
      return
    }
    if (!silent) addToast('error', errorText(err, 'error.loadMeta'))
  }
}

async function loadRepos(opts: { silent?: boolean } = {}): Promise<void> {
  listAbort?.abort()
  const ctrl = new AbortController()
  listAbort = ctrl
  const seq = ++listSeq
  if (!opts.silent) loading.value = true
  listError.value = ''
  try {
    const res = await fetchRepos({ ...query }, ctrl.signal)
    if (seq !== listSeq) return
    repos.value = res.items
    total.value = res.total
    totalPages.value = res.total_pages
    if (res.total_pages > 0 && query.page > res.total_pages) {
      query.page = res.total_pages
      syncURL()
      void loadRepos({ silent: true })
    }
  } catch (err) {
    if (isAbortError(err)) return
    if (seq !== listSeq) return
    if (err instanceof ApiError && err.status === 401) {
      await handleUnauthorized()
      return
    }
    listError.value = errorText(err, 'error.loadRepos')
  } finally {
    if (seq === listSeq) loading.value = false
  }
}

function refreshList(): void {
  syncURL()
  void loadRepos()
}

function applyFilters(): void {
  query.page = 1
  refreshList()
}

function submitSearch(): void {
  if (searchTimer) {
    window.clearTimeout(searchTimer)
    searchTimer = undefined
  }
  const next = searchInput.value.trim()
  if (next === query.q && query.page === 1) return
  query.q = next
  query.page = 1
  refreshList()
}

function onSearchInput(): void {
  if (searchTimer) window.clearTimeout(searchTimer)
  searchTimer = window.setTimeout(() => {
    searchTimer = undefined
    const next = searchInput.value.trim()
    if (next !== query.q) {
      query.q = next
      query.page = 1
      refreshList()
    }
  }, 350)
}

function clearSearch(): void {
  searchInput.value = ''
  submitSearch()
}

function selectCategory(v: string): void {
  if (v === '') query.category = ''
  else query.category = query.category === v ? '' : v
  applyFilters()
}

function quickActive(qf: QuickFilter): boolean {
  return !query.q && query.category === (qf.key === 'category' ? qf.value : '') && query.resource_type === (qf.key === 'resource_type' ? qf.value : '')
}

function applyQuick(qf: QuickFilter): void {
  const wasActive = quickActive(qf)
  Object.assign(query, DEFAULT_QUERY, { page_size: 24 })
  searchInput.value = ''
  if (!wasActive) {
    if (qf.key === 'category') query.category = qf.value
    else query.resource_type = qf.value
  }
  query.page = 1
  refreshList()
}

function toggleFavoriteFilter(): void {
  query.favorite = !query.favorite
  refreshList()
}

function resetFilters(): void {
  Object.assign(query, DEFAULT_QUERY, { page_size: 24 })
  searchInput.value = ''
  refreshList()
}

function goPage(p: number): void {
  if (p < 1 || p > totalPages.value || p === query.page || loading.value) return
  query.page = p
  refreshList()
  const el = document.querySelector('.results')
  if (el) el.scrollIntoView({ behavior: 'smooth', block: 'start' })
}

function goPageItem(p: number | 'gap'): void {
  if (typeof p === 'number') goPage(p)
}

async function toggleFavorite(repo: Repo): Promise<void> {
  if (favPending.has(repo.id)) return
  favPending.add(repo.id)
  const target = !repo.is_favorite
  try {
    const res = await setFavorite(repo.id, target)
    repo.is_favorite = res.is_favorite
    repo.favorite_at = res.favorite_at
    if (meta.value) {
      meta.value.favorite_count = Math.max(0, meta.value.favorite_count + (res.is_favorite ? 1 : -1))
    }
    addToast(
      'success',
      res.is_favorite
        ? t('toast.favoriteAdded', { name: repo.full_name })
        : t('toast.favoriteRemoved', { name: repo.full_name }),
    )
    if (query.favorite && !res.is_favorite) {
      await loadRepos({ silent: true })
      void loadMeta(true)
    }
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) {
      await handleUnauthorized()
      return
    }
    addToast('error', errorText(err, 'error.favorite'))
  } finally {
    favPending.delete(repo.id)
  }
}

function stopSyncPolling(): void {
  if (syncTimer) {
    window.clearInterval(syncTimer)
    syncTimer = undefined
  }
}

function ensureSyncPolling(): void {
  if (syncTimer) return
  syncTimer = window.setInterval(() => {
    void pollSync()
  }, 1500)
}

function statusLabel(status: string): string {
  switch (status) {
    case 'success':
      return t('sync.statusSuccess')
    case 'partial':
      return t('sync.statusPartial')
    case 'failed':
      return t('sync.statusFailed')
    case 'running':
      return t('sync.statusRunning')
    default:
      return status
  }
}

async function refreshSyncStatus(): Promise<SyncStatusResponse | null> {
  try {
    const st = await fetchSyncStatus()
    syncState.running = st.running
    syncState.run = st.run
    syncState.lastSuccess = st.last_success
    if (st.running) ensureSyncPolling()
    return st
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) {
      await handleUnauthorized()
    }
    return null
  }
}

async function pollSync(): Promise<void> {
  const st = await refreshSyncStatus()
  if (!st) return
  if (!st.running) {
    stopSyncPolling()
    const run = st.run
    await loadMeta(true)
    await loadRepos({ silent: true })
    if (run) {
      if (run.status === 'success') {
        addToast('success', t('sync.complete', { new: run.repos_new, updated: run.repos_upserted }))
      } else {
        const error = run.error_message ? (locale.value === 'en' ? '' : '：' + run.error_message) : ''
        addToast('info', t('sync.finished', { status: statusLabel(run.status), error }))
      }
    }
  }
}

async function triggerSync(): Promise<void> {
  if (syncState.running || maintenanceBusy.value) return
  try {
    await startSync()
    syncState.running = true
    await refreshSyncStatus()
    ensureSyncPolling()
    addToast('info', t('sync.started'))
  } catch (err) {
    if (err instanceof ApiError) {
      if (err.status === 409) {
        syncState.running = true
        ensureSyncPolling()
        addToast('info', t('sync.alreadyRunning'))
        return
      }
      if (err.status === 401) {
        await handleUnauthorized()
        return
      }
    }
    addToast('error', errorText(err, 'error.startSync'))
  }
}

async function triggerMaintenance(): Promise<void> {
  if (maintenanceBusy.value || syncState.running) return
  maintenanceBusy.value = true
  try {
    const rep = await runMaintenance()
    const removed = rep.repos_trimmed + rep.soft_limit_removed
    if (rep.status === 'blocked') {
      const reason = locale.value === 'en' ? t('maintenance.reasonFallback') : rep.block_reason || t('maintenance.reasonFallback')
      addToast('error', t('maintenance.blocked', { reason }))
    } else if (rep.status === 'warning') {
      addToast('info', t('maintenance.warning', { removed, bytes: formatBytes(rep.total_bytes_after) }))
    } else {
      addToast(
        'success',
        t('maintenance.success', {
          removed,
          bytes: formatBytes(rep.total_bytes_after),
          budget: formatBytes(rep.budget_bytes),
        }),
      )
    }
    await Promise.all([loadMeta(true), loadRepos({ silent: true }), refreshSyncStatus()])
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) {
      await handleUnauthorized()
      return
    }
    addToast('error', errorText(err, 'error.maintenance'))
  } finally {
    maintenanceBusy.value = false
  }
}

async function initReady(): Promise<void> {
  await Promise.all([loadMeta(), loadRepos(), refreshSyncStatus()])
}

async function boot(): Promise<void> {
  phase.value = 'boot'
  bootError.value = ''
  try {
    const s = await fetchSession()
    if (s) {
      session.value = s
      phase.value = 'ready'
      await initReady()
      return
    }
    const mode = await probeAuthMode()
    phase.value = mode === 'server' ? 'login' : 'local-token'
  } catch (err) {
    bootError.value = errorText(err, 'error.boot')
    phase.value = 'local-token'
  }
}

async function onLoginSuccess(s: SessionInfo): Promise<void> {
  session.value = s
  phase.value = 'ready'
  await initReady()
}

async function doLogout(): Promise<void> {
  try {
    await logout()
  } catch (err) {
    if (!(err instanceof ApiError && err.status === 401)) {
      addToast('error', errorText(err, 'error.logout'))
    }
  }
  confirmLogoutOpen.value = false
  session.value = null
  stopSyncPolling()
  repos.value = []
  meta.value = null
  phase.value = 'login'
}

async function doShutdown(): Promise<void> {
  if (shutdownBusy.value) return
  shutdownBusy.value = true
  try {
    await requestShutdown()
    confirmShutdownOpen.value = false
    phase.value = 'shutting'
    window.setTimeout(() => {
      phase.value = 'shutdown'
    }, 1400)
  } catch (err) {
    shutdownBusy.value = false
    confirmShutdownOpen.value = false
    addToast('error', errorText(err, 'error.shutdown'))
  }
}

watchEffect(() => {
  document.title = t('app.title')
  document.documentElement.lang = locale.value === 'zh' ? 'zh-CN' : 'en'
})

onMounted(() => {
  void boot()
})

onBeforeUnmount(() => {
  listAbort?.abort()
  stopSyncPolling()
  if (searchTimer) window.clearTimeout(searchTimer)
  for (const timer of toastTimers.values()) window.clearTimeout(timer)
  toastTimers.clear()
})
</script>

<template>
  <div class="app-root">
    <!-- Boot screen -->
    <main v-if="phase === 'boot'" class="center-screen">
      <div class="center-card">
        <span class="spinner spinner-lg" aria-hidden="true"></span>
        <h1>OpenAtlas</h1>
        <p>{{ t('boot.connecting') }}</p>
      </div>
    </main>

    <!-- Server login -->
    <LoginView v-else-if="phase === 'login'" @success="onLoginSuccess" />

    <!-- Local mode without a valid launch session -->
    <main v-else-if="phase === 'local-token'" class="auth-page">
      <section class="auth-card">
        <div class="auth-top">
          <div class="auth-brand">
            <span class="brand-mark brand-mark-lg" aria-hidden="true">
              <svg viewBox="0 0 64 64"><circle cx="32" cy="32" r="19" fill="none" stroke="currentColor" stroke-width="3.5"/><ellipse cx="32" cy="32" rx="8.5" ry="19" fill="none" stroke="currentColor" stroke-width="3.5"/><path d="M13 32h38M17 22h30M17 42h30" fill="none" stroke="currentColor" stroke-width="3.5" stroke-linecap="round"/></svg>
            </span>
            <div>
              <h1>{{ t('local.title') }}</h1>
              <p class="auth-sub">{{ t('local.sub') }}</p>
            </div>
          </div>
          <button type="button" class="lang-inline-btn" :aria-label="t('lang.switchAria')" data-testid="language-toggle" @click="toggleLocale">
            {{ t('lang.button') }}
          </button>
        </div>
        <p class="token-hint">
          {{ bootError || t('local.hint') }}
        </p>
        <button class="primary-btn auth-submit" type="button" @click="boot">{{ t('local.checkAgain') }}</button>
        <p class="auth-note">{{ t('local.note') }}</p>
      </section>
    </main>

    <!-- Shutdown screen -->
    <main v-else-if="phase === 'shutting' || phase === 'shutdown'" class="center-screen shutdown-screen">
      <div class="center-card">
        <span v-if="phase === 'shutting'" class="spinner spinner-lg" aria-hidden="true"></span>
        <span v-else class="shutdown-check" aria-hidden="true">
          <svg viewBox="0 0 24 24"><path d="M5 12.5l4.2 4.2L19 7" fill="none" stroke="currentColor" stroke-width="2.6" stroke-linecap="round" stroke-linejoin="round"/></svg>
        </span>
        <h1>{{ phase === 'shutting' ? t('shutdown.shuttingTitle') : t('shutdown.doneTitle') }}</h1>
        <p>{{ phase === 'shutting' ? t('shutdown.shuttingText') : t('shutdown.doneText') }}</p>
      </div>
    </main>

    <!-- Main application -->
    <template v-else>
      <header class="topbar">
        <div class="topbar-inner">
          <a class="brand" href="/" :aria-label="t('brand.homeAria')" @click.prevent="resetFilters">
            <span class="brand-mark" aria-hidden="true">
              <svg viewBox="0 0 64 64"><circle cx="32" cy="32" r="19" fill="none" stroke="currentColor" stroke-width="4"/><ellipse cx="32" cy="32" rx="8.5" ry="19" fill="none" stroke="currentColor" stroke-width="4"/><path d="M13 32h38M17 22h30M17 42h30" fill="none" stroke="currentColor" stroke-width="4" stroke-linecap="round"/></svg>
            </span>
            <span class="brand-text">OpenAtlas<span class="brand-sub">{{ t('brand.sub') }}</span></span>
          </a>
          <div class="topbar-actions">
            <span v-if="syncState.running" class="sync-progress" aria-live="polite">{{ syncButtonLabel }}</span>
            <button type="button" class="top-btn lang-btn" :aria-label="t('lang.switchAria')" data-testid="language-toggle" @click="toggleLocale">
              <svg viewBox="0 0 24 24" class="icon" aria-hidden="true"><circle cx="12" cy="12" r="9" fill="none" stroke="currentColor" stroke-width="1.8"/><path d="M3.5 12h17M12 3c2.8 2.6 4.2 5.6 4.2 9s-1.4 6.4-4.2 9c-2.8-2.6-4.2-5.6-4.2-9S9.2 5.6 12 3z" fill="none" stroke="currentColor" stroke-width="1.8"/></svg>
              <span>{{ t('lang.button') }}</span>
            </button>
            <button type="button" class="top-btn" :disabled="syncState.running || maintenanceBusy || meta?.maintenance_running" data-testid="maintenance-button" @click="triggerMaintenance">
              <svg viewBox="0 0 24 24" class="icon" :class="{ spin: maintenanceBusy || meta?.maintenance_running }" aria-hidden="true"><path d="M4 7h10M18 7h2M4 17h4M12 17h8" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"/><circle cx="16" cy="7" r="2" fill="none" stroke="currentColor" stroke-width="2"/><circle cx="10" cy="17" r="2" fill="none" stroke="currentColor" stroke-width="2"/></svg>
              <span>{{ maintenanceLabel }}</span>
            </button>
            <button type="button" class="top-btn" :disabled="syncState.running || maintenanceBusy || meta?.maintenance_running || meta?.features.can_sync === false" data-testid="sync-button" @click="triggerSync">
              <svg viewBox="0 0 24 24" class="icon" :class="{ spin: syncState.running }" aria-hidden="true"><path d="M20 12a8 8 0 10-2.6 5.9M20 5v5h-5" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>
              <span>{{ syncState.running ? t('header.syncButtonBusy') : t('header.syncButton') }}</span>
            </button>
            <button v-if="meta?.features.local_shutdown" type="button" class="top-btn top-btn-quit" data-testid="shutdown-button" @click="confirmShutdownOpen = true">
              <svg viewBox="0 0 24 24" class="icon" aria-hidden="true"><path d="M12 3v9M6.3 6.8a8 8 0 1011.4 0" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"/></svg>
              <span>{{ t('header.exitApp') }}</span>
            </button>
            <button v-else type="button" class="top-btn" data-testid="logout-button" @click="confirmLogoutOpen = true">
              <svg viewBox="0 0 24 24" class="icon" aria-hidden="true"><path d="M10 4H5v16h5M15 8l4 4-4 4M19 12H9" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>
              <span>{{ t('header.signOut') }}</span>
            </button>
          </div>
        </div>
        <div v-if="syncState.running" class="sync-bar" role="progressbar" :aria-label="t('header.syncAria')" :aria-valuemin="0" :aria-valuemax="100" :aria-valuenow="syncPercent">
          <div class="sync-bar-fill" :style="{ width: syncPercent + '%' }"></div>
        </div>
      </header>

      <main class="page">
        <div v-if="storageBlocked" class="error-banner storage-banner" role="alert" data-testid="storage-blocked-banner">
          <span><strong>{{ t('storage.writeProtection') }}</strong>{{ storageGuardText }}</span>
          <button type="button" class="ghost-btn" :disabled="maintenanceBusy || syncState.running" @click="triggerMaintenance">{{ t('storage.maintenanceNow') }}</button>
        </div>
        <section class="hero">
          <div class="hero-kicker"><span class="pulse-dot"></span>{{ t('hero.kicker') }}</div>
          <h1>{{ t('hero.titleLead') }}<span class="grad-text">{{ t('hero.titleAccent') }}</span></h1>
          <p class="hero-sub">{{ t('hero.sub') }}</p>
          <form class="search-box" role="search" @submit.prevent="submitSearch">
            <svg viewBox="0 0 24 24" class="icon search-icon" aria-hidden="true"><circle cx="11" cy="11" r="6.5" fill="none" stroke="currentColor" stroke-width="2"/><path d="M16 16l4.5 4.5" stroke="currentColor" stroke-width="2" stroke-linecap="round"/></svg>
            <input
              v-model="searchInput"
              class="search-input"
              type="search"
              name="q"
              maxlength="200"
              autocomplete="off"
              spellcheck="false"
              :placeholder="t('search.placeholder')"
              :aria-label="t('search.aria')"
              data-testid="search-input"
              @input="onSearchInput"
            />
            <button v-if="searchInput" type="button" class="search-clear" :aria-label="t('search.clear')" @click="clearSearch">×</button>
            <button type="submit" class="search-submit">{{ t('search.submit') }}</button>
          </form>
          <div class="quick-filters">
            <span class="quick-label">{{ t('quick.label') }}</span>
            <button
              v-for="qf in QUICK_FILTERS"
              :key="qf.key + qf.value"
              type="button"
              class="quick-chip"
              :class="{ active: quickActive(qf) }"
              @click="applyQuick(qf)"
            >
              {{ t(qf.labelKey) }}
            </button>
          </div>
        </section>

        <section class="filter-panel" :aria-label="t('filters.aria')">
          <div class="filter-row categories-row" role="group" :aria-label="t('filters.categoriesAria')">
            <button type="button" class="cat-chip" :class="{ active: query.category === '' }" @click="selectCategory('')">
              {{ t('common.all') }}<span class="chip-count">{{ meta ? meta.total_repos : '…' }}</span>
            </button>
            <button
              v-for="c in categoryOptions"
              :key="c.value"
              type="button"
              class="cat-chip"
              :class="{ active: query.category === c.value }"
              :aria-pressed="query.category === c.value"
              :data-category="c.value"
              @click="selectCategory(c.value)"
            >
              {{ c.displayLabel }}<span class="chip-count">{{ c.count }}</span>
            </button>
          </div>
          <div class="filter-row controls-row">
            <label class="select-wrap">
              <span class="select-label">{{ t('filters.resourceType') }}</span>
              <select v-model="query.resource_type" data-testid="filter-resource-type" @change="applyFilters">
                <option value="">{{ t('common.all') }}</option>
                <option v-for="r in resourceTypeOptions" :key="r.value" :value="r.value">{{ r.displayLabel }} ({{ r.count }})</option>
              </select>
            </label>
            <label class="select-wrap">
              <span class="select-label">{{ t('filters.language') }}</span>
              <select v-model="query.language" data-testid="filter-language" @change="applyFilters">
                <option value="">{{ t('common.all') }}</option>
                <option v-for="l in languages" :key="l.value" :value="l.value">{{ l.label || l.value }} ({{ l.count }})</option>
              </select>
            </label>
            <label class="select-wrap">
              <span class="select-label">{{ t('filters.stars') }}</span>
              <select v-model.number="query.min_stars" @change="applyFilters">
                <option :value="0">{{ t('common.any') }}</option>
                <option :value="100">≥ 100</option>
                <option :value="1000">≥ 1,000</option>
                <option :value="5000">≥ 5,000</option>
                <option :value="10000">≥ 10,000</option>
              </select>
            </label>
            <label class="select-wrap">
              <span class="select-label">{{ t('filters.updated') }}</span>
              <select v-model.number="query.updated_days" @change="applyFilters">
                <option :value="0">{{ t('common.any') }}</option>
                <option :value="7">{{ t('filters.updated7') }}</option>
                <option :value="30">{{ t('filters.updated30') }}</option>
                <option :value="90">{{ t('filters.updated90') }}</option>
                <option :value="365">{{ t('filters.updated365') }}</option>
              </select>
            </label>
            <label class="select-wrap">
              <span class="select-label">{{ t('filters.license') }}</span>
              <select v-model="query.license" data-testid="filter-license" @change="applyFilters">
                <option value="">{{ t('common.all') }}</option>
                <option v-for="l in licenseOptions" :key="l.value" :value="l.value">{{ l.displayLabel }} ({{ l.count }})</option>
              </select>
            </label>
            <label class="select-wrap">
              <span class="select-label">{{ t('filters.fork') }}</span>
              <select v-model="query.fork" data-testid="filter-fork" @change="applyFilters">
                <option value="exclude">{{ t('filters.forkExclude') }}</option>
                <option value="include">{{ t('filters.forkInclude') }}</option>
                <option value="only">{{ t('filters.forkOnly') }}</option>
              </select>
            </label>
            <label class="select-wrap">
              <span class="select-label">{{ t('filters.archived') }}</span>
              <select v-model="query.archived" @change="applyFilters">
                <option value="exclude">{{ t('filters.archivedExclude') }}</option>
                <option value="include">{{ t('filters.archivedInclude') }}</option>
                <option value="only">{{ t('filters.archivedOnly') }}</option>
              </select>
            </label>
            <label class="select-wrap">
              <span class="select-label">{{ t('filters.sort') }}</span>
              <select v-model="query.sort" data-testid="sort-select" @change="applyFilters">
                <option value="relevance">{{ t('filters.sortRelevance') }}</option>
                <option value="stars">{{ t('filters.sortStars') }}</option>
                <option value="pushed">{{ t('filters.sortPushed') }}</option>
                <option value="name">{{ t('filters.sortName') }}</option>
              </select>
            </label>
            <button
              type="button"
              class="fav-filter-btn"
              :class="{ active: query.favorite }"
              :aria-pressed="query.favorite"
              data-testid="favorite-filter"
              @click="toggleFavoriteFilter"
            >
              <svg viewBox="0 0 24 24" class="icon" aria-hidden="true"><path d="M12 20.4l-1.45-1.32C5.4 14.36 2.5 11.72 2.5 8.5 2.5 5.9 4.54 4 7.1 4c1.5 0 2.95.7 3.9 1.82C11.95 4.7 13.4 4 14.9 4 17.46 4 19.5 5.9 19.5 8.5c0 3.22-2.9 5.86-8.05 10.58L12 20.4z" :fill="query.favorite ? 'currentColor' : 'none'" stroke="currentColor" stroke-width="1.8" stroke-linejoin="round"/></svg>
              <span>{{ t('filters.favorites') }}</span>
              <span class="chip-count">{{ meta ? meta.favorite_count : 0 }}</span>
            </button>
            <button v-if="activeFilterCount > 0" type="button" class="reset-btn" @click="resetFilters">
              {{ t('filters.reset') }}<span class="reset-count">{{ activeFilterCount }}</span>
            </button>
          </div>
        </section>

        <section class="results" aria-live="polite">
          <div class="results-head">
            <div class="results-summary">
              <strong>{{ summaryPrimary }}</strong>
              <span v-if="summarySecondary" class="summary-secondary">{{ summarySecondary }}</span>
            </div>
            <div class="results-updated">
              <span data-testid="last-sync-text">{{ t('results.lastSyncPrefix') }}{{ lastSyncText }}</span>
              <span v-if="lastAttemptText" class="summary-secondary" data-testid="last-attempt-text">{{ lastAttemptText }}</span>
            </div>
          </div>

          <div v-if="listError" class="error-banner" role="alert">
            <span>{{ listError }}</span>
            <button type="button" class="ghost-btn" @click="loadRepos()">{{ t('results.retry') }}</button>
          </div>

          <div v-if="loading && repos.length === 0" class="repo-grid" :aria-label="t('results.loadingAria')">
            <div v-for="n in 6" :key="n" class="repo-card skeleton-card" aria-hidden="true">
              <div class="skeleton skeleton-head"></div>
              <div class="skeleton skeleton-line"></div>
              <div class="skeleton skeleton-line short"></div>
              <div class="skeleton skeleton-foot"></div>
            </div>
          </div>

          <template v-else-if="repos.length > 0">
            <div class="repo-grid" :class="{ 'is-refreshing': loading }">
              <RepoCard v-for="repo in repos" :key="repo.id" :repo="repo" @toggle-favorite="toggleFavorite" />
            </div>
            <nav v-if="totalPages > 1" class="pagination" :aria-label="t('results.paginationAria')">
              <button type="button" class="page-btn" :disabled="query.page <= 1 || loading" @click="goPage(query.page - 1)">{{ t('results.prev') }}</button>
              <template v-for="(p, idx) in pageNumbers" :key="String(p) + '-' + idx">
                <span v-if="p === 'gap'" class="page-gap">…</span>
                <button
                  v-else
                  type="button"
                  class="page-btn page-num"
                  :class="{ active: p === query.page }"
                  :aria-current="p === query.page ? 'page' : undefined"
                  @click="goPageItem(p)"
                >
                  {{ p }}
                </button>
              </template>
              <button type="button" class="page-btn" :disabled="query.page >= totalPages || loading" @click="goPage(query.page + 1)">{{ t('results.next') }}</button>
            </nav>
          </template>

          <div v-else-if="!loading" class="empty-state">
            <div class="empty-icon" aria-hidden="true">
              <svg viewBox="0 0 64 64"><circle cx="28" cy="28" r="16" fill="none" stroke="currentColor" stroke-width="3"/><path d="M40 40l12 12" stroke="currentColor" stroke-width="3" stroke-linecap="round"/></svg>
            </div>
            <h2>{{ meta && meta.total_repos === 0 ? t('results.emptyCatalogTitle') : t('results.emptyMatchTitle') }}</h2>
            <p>{{ meta && meta.total_repos === 0 ? t('results.emptyCatalogText') : t('results.emptyMatchText') }}</p>
            <div class="empty-actions">
              <button v-if="activeFilterCount > 0" type="button" class="primary-btn" @click="resetFilters">{{ t('results.clearFilters') }}</button>
              <button v-if="meta && meta.total_repos === 0" type="button" class="primary-btn" :disabled="syncState.running" @click="triggerSync">{{ t('results.syncNow') }}</button>
            </div>
          </div>
        </section>

        <footer class="footer">
          <div class="footer-main">
            <span class="footer-brand">OpenAtlas <span class="footer-ver">v{{ meta?.version || session?.version || '1.1.0' }}</span></span>
            <span>{{ t('footer.tagline') }}</span>
          </div>
          <div v-if="meta" class="footer-meta">
            <span data-testid="storage-usage">{{ t('footer.storageUsage', { used: formatBytes(meta.storage.total_bytes), budget: formatBytes(meta.storage.budget_bytes) }) }}</span>
            <span>{{ t('footer.database', { usage: dbUsageText }) }}</span>
            <span>{{ t('footer.limit', { count: meta.max_repos.toLocaleString() }) }}</span>
            <span>{{ meta.mode === 'local' ? t('footer.localMode') : t('footer.serverMode') }}</span>
          </div>
        </footer>
      </main>
    </template>

    <ConfirmDialog
      :open="confirmShutdownOpen"
      :title="t('confirm.shutdownTitle')"
      :message="t('confirm.shutdownMessage')"
      :confirm-label="t('confirm.shutdownConfirm')"
      danger
      :busy="shutdownBusy"
      @confirm="doShutdown"
      @cancel="confirmShutdownOpen = false"
    />
    <ConfirmDialog
      :open="confirmLogoutOpen"
      :title="t('confirm.logoutTitle')"
      :message="t('confirm.logoutMessage')"
      :confirm-label="t('confirm.logoutConfirm')"
      @confirm="doLogout"
      @cancel="confirmLogoutOpen = false"
    />

    <div class="toast-stack" aria-live="polite" aria-atomic="false">
      <div v-for="toast in toasts" :key="toast.id" class="toast" :class="'toast-' + toast.type" role="status">
        <span class="toast-dot" aria-hidden="true"></span>
        <span class="toast-msg">{{ toast.message }}</span>
        <button type="button" class="toast-close" :aria-label="t('toast.dismiss')" @click="dismissToast(toast.id)">×</button>
      </div>
    </div>
  </div>
</template>