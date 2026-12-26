<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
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

type Phase = 'boot' | 'login' | 'local-token' | 'ready' | 'shutting' | 'shutdown'
type ToastType = 'info' | 'success' | 'error'
interface Toast {
  id: number
  type: ToastType
  message: string
}
interface QuickFilter {
  label: string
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
  { label: 'MCP 服务', key: 'resource_type', value: 'mcp' },
  { label: 'Agent 智能体', key: 'resource_type', value: 'agent' },
  { label: '机器人', key: 'category', value: 'robotics' },
  { label: '嵌入式', key: 'category', value: 'embedded' },
  { label: '系统与网络', key: 'category', value: 'systems' },
  { label: '工业工程', key: 'category', value: 'engineering' },
  { label: 'GIS 测绘', key: 'category', value: 'gis' },
  { label: '开发工具', key: 'category', value: 'devtools' },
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
  if (loading.value && repos.value.length === 0) return '正在检索…'
  return `共 ${total.value.toLocaleString()} 个项目`
})

const summarySecondary = computed(() => {
  if (total.value === 0 || totalPages.value === 0) return ''
  const start = (query.page - 1) * query.page_size + 1
  const end = Math.min(total.value, query.page * query.page_size)
  const qPart = query.q.trim() ? ` · 搜索“${query.q.trim()}”` : ''
  return `第 ${start}–${end} 个 · 第 ${query.page} / ${totalPages.value} 页${qPart}`
})

const lastSyncText = computed(() => {
  const successIso = meta.value?.last_success?.finished_at || syncState.lastSuccess?.finished_at || ''
  if (successIso) return formatDateTime(successIso)
  const seed = meta.value?.seed_generated_at || ''
  if (seed) return `内置种子快照（${formatDateOnly(seed)}），尚未在线同步`
  return '尚未同步'
})

const lastAttemptText = computed(() => {
  const run = syncState.run || meta.value?.last_sync
  if (!run || run.status === 'success' || run.status === 'running' || !run.finished_at) return ''
  return `最近尝试：${formatDateTime(run.finished_at)}（${statusLabel(run.status)}）`
})

function formatDateOnly(iso: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
}

const storageBlocked = computed(() => !!meta.value?.storage?.blocked)
const storageGuardText = computed(() => meta.value?.storage?.block_reason || '存储空间已超过预算，已暂停写入与同步；请执行存储维护。')

const maintenanceLabel = computed(() => {
  if (maintenanceBusy.value || meta.value?.maintenance_running) return '维护中…'
  return '存储维护'
})

const syncPercent = computed(() => {
  const run = syncState.run
  if (!run || !run.queries_total) return 8
  return Math.max(4, Math.min(100, Math.round((run.queries_done / run.queries_total) * 100)))
})

const syncButtonLabel = computed(() => {
  if (!syncState.running) return '同步数据'
  const run = syncState.run
  if (run && run.queries_total > 0) return `同步中 ${run.queries_done}/${run.queries_total}`
  return '同步中…'
})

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
  return `${formatBytes(meta.value.db_bytes)} / 软上限 ${formatBytes(meta.value.db_soft_limit_bytes)}`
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
    if (!silent) addToast('error', err instanceof Error ? err.message : '读取元数据失败')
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
    listError.value = err instanceof Error ? err.message : '加载项目失败'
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
    addToast('success', res.is_favorite ? `已收藏 ${repo.full_name}` : `已取消收藏 ${repo.full_name}`)
    if (query.favorite && !res.is_favorite) {
      await loadRepos({ silent: true })
      void loadMeta(true)
    }
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) {
      await handleUnauthorized()
      return
    }
    addToast('error', err instanceof Error ? err.message : '更新收藏失败')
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
      return '成功'
    case 'partial':
      return '部分成功'
    case 'failed':
      return '失败'
    case 'running':
      return '进行中'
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
        addToast('success', `同步完成：新增 ${run.repos_new} 个，更新 ${run.repos_upserted} 个`)
      } else {
        addToast('info', `同步结束（${statusLabel(run.status)}）${run.error_message ? '：' + run.error_message : ''}`)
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
    addToast('info', '已开始同步 GitHub 项目，完成后会自动刷新列表')
  } catch (err) {
    if (err instanceof ApiError) {
      if (err.status === 409) {
        syncState.running = true
        ensureSyncPolling()
        addToast('info', '已有同步任务正在运行')
        return
      }
      if (err.status === 401) {
        await handleUnauthorized()
        return
      }
    }
    addToast('error', err instanceof Error ? err.message : '启动同步失败')
  }
}

async function triggerMaintenance(): Promise<void> {
  if (maintenanceBusy.value || syncState.running) return
  maintenanceBusy.value = true
  try {
    const rep = await runMaintenance()
    if (rep.status === 'blocked') {
      addToast('error', `存储仍超过预算：${rep.block_reason || '请检查数据目录中的备份/日志等文件'}`)
    } else if (rep.status === 'warning') {
      addToast('info', `维护完成（有提醒）：清理 ${rep.repos_trimmed + rep.soft_limit_removed} 条记录，当前占用 ${formatBytes(rep.total_bytes_after)}`)
    } else {
      addToast('success', `维护完成：清理 ${rep.repos_trimmed + rep.soft_limit_removed} 条记录，当前占用 ${formatBytes(rep.total_bytes_after)} / 预算 ${formatBytes(rep.budget_bytes)}`)
    }
    await Promise.all([loadMeta(true), loadRepos({ silent: true }), refreshSyncStatus()])
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) {
      await handleUnauthorized()
      return
    }
    addToast('error', err instanceof Error ? err.message : '维护失败')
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
    if (err instanceof ApiError && err.status === 0) {
      bootError.value = err.message
    } else {
      bootError.value = err instanceof Error ? err.message : '启动失败'
    }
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
      addToast('error', err instanceof Error ? err.message : '退出登录失败')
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
    addToast('error', err instanceof Error ? err.message : '退出应用失败')
  }
}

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
        <p>正在连接本地服务…</p>
      </div>
    </main>

    <!-- Server login -->
    <LoginView v-else-if="phase === 'login'" @success="onLoginSuccess" />

    <!-- Local mode without a valid launch session -->
    <main v-else-if="phase === 'local-token'" class="auth-page">
      <section class="auth-card">
        <div class="auth-brand">
          <span class="brand-mark brand-mark-lg" aria-hidden="true">
            <svg viewBox="0 0 64 64"><circle cx="32" cy="32" r="19" fill="none" stroke="currentColor" stroke-width="3.5"/><ellipse cx="32" cy="32" rx="8.5" ry="19" fill="none" stroke="currentColor" stroke-width="3.5"/><path d="M13 32h38M17 22h30M17 42h30" fill="none" stroke="currentColor" stroke-width="3.5" stroke-linecap="round"/></svg>
          </span>
          <div>
            <h1>请从桌面程序打开</h1>
            <p class="auth-sub">本地模式需要启动令牌</p>
          </div>
        </div>
        <p class="token-hint">
          {{ bootError || '当前页面缺少有效的本地会话。请双击 OpenAtlas 启动程序，它会自动打开已授权的页面。' }}
        </p>
        <button class="primary-btn auth-submit" type="button" @click="boot">重新检测</button>
        <p class="auth-note">本地模式只监听 127.0.0.1，且每次启动都会生成新的随机令牌；请勿从其他设备访问本页面。</p>
      </section>
    </main>

    <!-- Shutdown screen -->
    <main v-else-if="phase === 'shutting' || phase === 'shutdown'" class="center-screen shutdown-screen">
      <div class="center-card">
        <span v-if="phase === 'shutting'" class="spinner spinner-lg" aria-hidden="true"></span>
        <span v-else class="shutdown-check" aria-hidden="true">
          <svg viewBox="0 0 24 24"><path d="M5 12.5l4.2 4.2L19 7" fill="none" stroke="currentColor" stroke-width="2.6" stroke-linecap="round" stroke-linejoin="round"/></svg>
        </span>
        <h1>{{ phase === 'shutting' ? '正在安全退出…' : 'OpenAtlas 已安全退出' }}</h1>
        <p>{{ phase === 'shutting' ? '正在保存数据并关闭本机服务' : '本机服务已停止，可以关闭此浏览器页面。' }}</p>
      </div>
    </main>

    <!-- Main application -->
    <template v-else>
      <header class="topbar">
        <div class="topbar-inner">
          <a class="brand" href="/" aria-label="OpenAtlas 首页" @click.prevent="resetFilters">
            <span class="brand-mark" aria-hidden="true">
              <svg viewBox="0 0 64 64"><circle cx="32" cy="32" r="19" fill="none" stroke="currentColor" stroke-width="4"/><ellipse cx="32" cy="32" rx="8.5" ry="19" fill="none" stroke="currentColor" stroke-width="4"/><path d="M13 32h38M17 22h30M17 42h30" fill="none" stroke="currentColor" stroke-width="4" stroke-linecap="round"/></svg>
            </span>
            <span class="brand-text">OpenAtlas<span class="brand-sub">开源项目图谱</span></span>
          </a>
          <div class="topbar-actions">
            <span v-if="syncState.running" class="sync-progress" aria-live="polite">{{ syncButtonLabel }}</span>
            <button type="button" class="top-btn" :disabled="syncState.running || maintenanceBusy || meta?.maintenance_running" data-testid="maintenance-button" @click="triggerMaintenance">
              <svg viewBox="0 0 24 24" class="icon" :class="{ spin: maintenanceBusy || meta?.maintenance_running }" aria-hidden="true"><path d="M4 7h10M18 7h2M4 17h4M12 17h8" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"/><circle cx="16" cy="7" r="2" fill="none" stroke="currentColor" stroke-width="2"/><circle cx="10" cy="17" r="2" fill="none" stroke="currentColor" stroke-width="2"/></svg>
              <span>{{ maintenanceLabel }}</span>
            </button>
            <button type="button" class="top-btn" :disabled="syncState.running || maintenanceBusy || meta?.maintenance_running || meta?.features.can_sync === false" data-testid="sync-button" @click="triggerSync">
              <svg viewBox="0 0 24 24" class="icon" :class="{ spin: syncState.running }" aria-hidden="true"><path d="M20 12a8 8 0 10-2.6 5.9M20 5v5h-5" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>
              <span>{{ syncState.running ? '同步中' : '同步数据' }}</span>
            </button>
            <button v-if="meta?.features.local_shutdown" type="button" class="top-btn top-btn-quit" data-testid="shutdown-button" @click="confirmShutdownOpen = true">
              <svg viewBox="0 0 24 24" class="icon" aria-hidden="true"><path d="M12 3v9M6.3 6.8a8 8 0 1011.4 0" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"/></svg>
              <span>退出应用</span>
            </button>
            <button v-else type="button" class="top-btn" data-testid="logout-button" @click="confirmLogoutOpen = true">
              <svg viewBox="0 0 24 24" class="icon" aria-hidden="true"><path d="M10 4H5v16h5M15 8l4 4-4 4M19 12H9" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>
              <span>退出登录</span>
            </button>
          </div>
        </div>
        <div v-if="syncState.running" class="sync-bar" role="progressbar" aria-label="同步进度" :aria-valuemin="0" :aria-valuemax="100" :aria-valuenow="syncPercent">
          <div class="sync-bar-fill" :style="{ width: syncPercent + '%' }"></div>
        </div>
      </header>

      <main class="page">
        <div v-if="storageBlocked" class="error-banner storage-banner" role="alert" data-testid="storage-blocked-banner">
          <span><strong>写入保护已启用：</strong>{{ storageGuardText }}</span>
          <button type="button" class="ghost-btn" :disabled="maintenanceBusy || syncState.running" @click="triggerMaintenance">立即清理与维护</button>
        </div>
        <section class="hero">
          <div class="hero-kicker"><span class="pulse-dot"></span>免费 · 开源 · 个人自部署</div>
          <h1>发现值得一用的<span class="grad-text">开源项目</span></h1>
          <p class="hero-sub">汇集 GitHub 全领域项目与 AI 生态资源（MCP · Skill · Agent · Plugin · Prompt），免费离线检索，不托管、不执行任何第三方代码。</p>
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
              placeholder="搜索项目名称、简介、语言、主题…（例如：mcp server、机器人、kubernetes）"
              aria-label="搜索项目"
              data-testid="search-input"
              @input="onSearchInput"
            />
            <button v-if="searchInput" type="button" class="search-clear" aria-label="清空搜索" @click="clearSearch">×</button>
            <button type="submit" class="search-submit">搜索</button>
          </form>
          <div class="quick-filters">
            <span class="quick-label">快速发现</span>
            <button
              v-for="qf in QUICK_FILTERS"
              :key="qf.key + qf.value"
              type="button"
              class="quick-chip"
              :class="{ active: quickActive(qf) }"
              @click="applyQuick(qf)"
            >
              {{ qf.label }}
            </button>
          </div>
        </section>

        <section class="filter-panel" aria-label="筛选条件">
          <div class="filter-row categories-row" role="group" aria-label="分类">
            <button type="button" class="cat-chip" :class="{ active: query.category === '' }" @click="selectCategory('')">
              全部<span class="chip-count">{{ meta ? meta.total_repos : '…' }}</span>
            </button>
            <button
              v-for="c in categories"
              :key="c.value"
              type="button"
              class="cat-chip"
              :class="{ active: query.category === c.value }"
              :aria-pressed="query.category === c.value"
              :data-category="c.value"
              @click="selectCategory(c.value)"
            >
              {{ c.label }}<span class="chip-count">{{ c.count }}</span>
            </button>
          </div>
          <div class="filter-row controls-row">
            <label class="select-wrap">
              <span class="select-label">资源类型</span>
              <select v-model="query.resource_type" data-testid="filter-resource-type" @change="applyFilters">
                <option value="">全部</option>
                <option v-for="r in resourceTypes" :key="r.value" :value="r.value">{{ r.label }}（{{ r.count }}）</option>
              </select>
            </label>
            <label class="select-wrap">
              <span class="select-label">语言</span>
              <select v-model="query.language" data-testid="filter-language" @change="applyFilters">
                <option value="">全部</option>
                <option v-for="l in languages" :key="l.value" :value="l.value">{{ l.label || l.value }}（{{ l.count }}）</option>
              </select>
            </label>
            <label class="select-wrap">
              <span class="select-label">Stars</span>
              <select v-model.number="query.min_stars" @change="applyFilters">
                <option :value="0">不限</option>
                <option :value="100">≥ 100</option>
                <option :value="1000">≥ 1,000</option>
                <option :value="5000">≥ 5,000</option>
                <option :value="10000">≥ 10,000</option>
              </select>
            </label>
            <label class="select-wrap">
              <span class="select-label">更新时间</span>
              <select v-model.number="query.updated_days" @change="applyFilters">
                <option :value="0">不限</option>
                <option :value="7">近 7 天</option>
                <option :value="30">近 30 天</option>
                <option :value="90">近 90 天</option>
                <option :value="365">近 1 年</option>
              </select>
            </label>
            <label class="select-wrap">
              <span class="select-label">许可证</span>
              <select v-model="query.license" data-testid="filter-license" @change="applyFilters">
                <option value="">全部</option>
                <option v-for="l in licenses" :key="l.value" :value="l.value">{{ l.label || l.value }}（{{ l.count }}）</option>
              </select>
            </label>
            <label class="select-wrap">
              <span class="select-label">Fork</span>
              <select v-model="query.fork" data-testid="filter-fork" @change="applyFilters">
                <option value="exclude">排除 Fork</option>
                <option value="include">包含 Fork</option>
                <option value="only">仅 Fork</option>
              </select>
            </label>
            <label class="select-wrap">
              <span class="select-label">归档状态</span>
              <select v-model="query.archived" @change="applyFilters">
                <option value="exclude">排除归档</option>
                <option value="include">包含归档</option>
                <option value="only">仅归档</option>
              </select>
            </label>
            <label class="select-wrap">
              <span class="select-label">排序</span>
              <select v-model="query.sort" data-testid="sort-select" @change="applyFilters">
                <option value="relevance">相关度</option>
                <option value="stars">Star 最多</option>
                <option value="pushed">最近更新</option>
                <option value="name">名称 A–Z</option>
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
              <span>我的收藏</span>
              <span class="chip-count">{{ meta ? meta.favorite_count : 0 }}</span>
            </button>
            <button v-if="activeFilterCount > 0" type="button" class="reset-btn" @click="resetFilters">
              重置筛选<span class="reset-count">{{ activeFilterCount }}</span>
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
              <span data-testid="last-sync-text">最近成功同步：{{ lastSyncText }}</span>
              <span v-if="lastAttemptText" class="summary-secondary" data-testid="last-attempt-text">{{ lastAttemptText }}</span>
            </div>
          </div>

          <div v-if="listError" class="error-banner" role="alert">
            <span>{{ listError }}</span>
            <button type="button" class="ghost-btn" @click="loadRepos()">重试</button>
          </div>

          <div v-if="loading && repos.length === 0" class="repo-grid" aria-label="正在加载项目">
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
            <nav v-if="totalPages > 1" class="pagination" aria-label="分页">
              <button type="button" class="page-btn" :disabled="query.page <= 1 || loading" @click="goPage(query.page - 1)">上一页</button>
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
              <button type="button" class="page-btn" :disabled="query.page >= totalPages || loading" @click="goPage(query.page + 1)">下一页</button>
            </nav>
          </template>

          <div v-else-if="!loading" class="empty-state">
            <div class="empty-icon" aria-hidden="true">
              <svg viewBox="0 0 64 64"><circle cx="28" cy="28" r="16" fill="none" stroke="currentColor" stroke-width="3"/><path d="M40 40l12 12" stroke="currentColor" stroke-width="3" stroke-linecap="round"/></svg>
            </div>
            <h2>{{ meta && meta.total_repos === 0 ? '目录还是空的' : '没有找到匹配的项目' }}</h2>
            <p>{{ meta && meta.total_repos === 0 ? '点击“同步数据”从 GitHub 获取项目，或等待后台定时同步完成。' : '试试减少关键词、放宽筛选条件，或按 Star 数量排序浏览全部项目。' }}</p>
            <div class="empty-actions">
              <button v-if="activeFilterCount > 0" type="button" class="primary-btn" @click="resetFilters">清空筛选条件</button>
              <button v-if="meta && meta.total_repos === 0" type="button" class="primary-btn" :disabled="syncState.running" @click="triggerSync">立即同步数据</button>
            </div>
          </div>
        </section>

        <footer class="footer">
          <div class="footer-main">
            <span class="footer-brand">OpenAtlas <span class="footer-ver">v{{ meta?.version || session?.version || '1.0.0-rc3' }}</span></span>
            <span>免费开源 · 数据来自 GitHub 公共 API · 不托管、不执行、不测试任何第三方项目</span>
          </div>
          <div v-if="meta" class="footer-meta">
            <span data-testid="storage-usage">数据占用 {{ formatBytes(meta.storage.total_bytes) }} / 总预算 {{ formatBytes(meta.storage.budget_bytes) }}</span>
            <span>数据库 {{ dbUsageText }}</span>
            <span>收录上限 {{ meta.max_repos.toLocaleString() }} 个项目</span>
            <span>{{ meta.mode === 'local' ? '本地模式 · 仅本机可访问' : '服务器模式 · 远程安全访问' }}</span>
          </div>
        </footer>
      </main>
    </template>

    <ConfirmDialog
      :open="confirmShutdownOpen"
      title="退出 OpenAtlas？"
      message="退出后本机服务将安全停止，收藏与设置已保存在本机。退出完成后可关闭此浏览器页面。"
      confirm-label="退出应用"
      danger
      :busy="shutdownBusy"
      @confirm="doShutdown"
      @cancel="confirmShutdownOpen = false"
    />
    <ConfirmDialog
      :open="confirmLogoutOpen"
      title="退出登录？"
      message="将清除当前登录会话，下次访问需要重新输入管理员密码。"
      confirm-label="退出登录"
      @confirm="doLogout"
      @cancel="confirmLogoutOpen = false"
    />

    <div class="toast-stack" aria-live="polite" aria-atomic="false">
      <div v-for="t in toasts" :key="t.id" class="toast" :class="'toast-' + t.type" role="status">
        <span class="toast-dot" aria-hidden="true"></span>
        <span class="toast-msg">{{ t.message }}</span>
        <button type="button" class="toast-close" aria-label="关闭提示" @click="dismissToast(t.id)">×</button>
      </div>
    </div>
  </div>
</template>