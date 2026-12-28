import { ref } from 'vue'

export type Locale = 'zh' | 'en'

const STORAGE_KEY = 'openatlas_locale'

const zh = {
  'app.title': 'OpenAtlas · 开源项目图谱',
  'brand.sub': '开源项目图谱',
  'brand.homeAria': 'OpenAtlas 首页',
  'lang.switchAria': 'Switch to English',
  'lang.button': 'EN',

  'common.all': '全部',
  'common.any': '不限',
  'common.cancel': '取消',
  'common.confirm': '确定',
  'common.processing': '处理中…',

  'boot.connecting': '正在连接本地服务…',

  'auth.loginTitle': '登录 OpenAtlas',
  'auth.loginSub': '服务器模式 · 仅部署者本人可访问',
  'auth.username': '用户名',
  'auth.password': '密码',
  'auth.passwordPlaceholder': '请输入管理员密码',
  'auth.showPassword': '显示密码',
  'auth.hidePassword': '隐藏密码',
  'auth.show': '显示',
  'auth.hide': '隐藏',
  'auth.signingIn': '正在登录…',
  'auth.wait': '请等待 {seconds} 秒',
  'auth.signIn': '登录',
  'auth.note': 'OpenAtlas 不含任何在线追踪或第三方资源；登录会话保存在内存中，重启服务后需重新登录。',
  'auth.error.required': '请输入用户名和密码',
  'auth.error.busy': '当前登录请求较多，请稍后重试',
  'auth.error.tooMany': '登录失败次数过多，请在 {seconds} 秒后重试',
  'auth.error.invalid': '用户名或密码错误',
  'auth.error.localMode': '当前为本地模式，请通过桌面程序启动 OpenAtlas',
  'auth.error.generic': '登录失败，请稍后重试',

  'local.title': '请从桌面程序打开',
  'local.sub': '本地模式需要启动令牌',
  'local.hint': '当前页面缺少有效的本地会话。请双击 OpenAtlas 启动程序，它会自动打开已授权的页面。',
  'local.checkAgain': '重新检测',
  'local.note': '本地模式只监听 127.0.0.1，且每次启动都会生成新的随机令牌；请勿从其他设备访问本页面。',

  'shutdown.shuttingTitle': '正在安全退出…',
  'shutdown.doneTitle': 'OpenAtlas 已安全退出',
  'shutdown.shuttingText': '正在保存数据并关闭本机服务',
  'shutdown.doneText': '本机服务已停止，可以关闭此浏览器页面。',

  'header.maintenanceBusy': '维护中…',
  'header.maintenance': '存储维护',
  'header.syncProgress': '同步中 {done}/{total}',
  'header.syncBusyShort': '同步中…',
  'header.syncButton': '同步数据',
  'header.syncButtonBusy': '同步中',
  'header.exitApp': '退出应用',
  'header.signOut': '退出登录',
  'header.syncAria': '同步进度',

  'storage.writeProtection': '写入保护已启用：',
  'storage.guardFallback': '存储空间已超过预算，已暂停写入与同步；请执行存储维护。',
  'storage.maintenanceNow': '立即清理与维护',

  'hero.kicker': '免费 · 开源 · 个人自部署',
  'hero.titleLead': '发现值得一用的',
  'hero.titleAccent': '开源项目',
  'hero.sub': '汇集 GitHub 全领域项目与 AI 生态资源（MCP · Skill · Agent · Plugin · Prompt），免费离线检索，不托管、不执行任何第三方代码。',

  'search.placeholder': '搜索项目名称、简介、语言、主题…（例如：mcp server、机器人、kubernetes）',
  'search.aria': '搜索项目',
  'search.clear': '清空搜索',
  'search.submit': '搜索',
  'quick.label': '快速发现',

  'quick.mcp': 'MCP 服务',
  'quick.agent': 'Agent 智能体',
  'quick.robotics': '机器人',
  'quick.embedded': '嵌入式',
  'quick.systems': '系统与网络',
  'quick.engineering': '工业工程',
  'quick.gis': 'GIS 测绘',
  'quick.devtools': '开发工具',

  'filters.aria': '筛选条件',
  'filters.categoriesAria': '分类',
  'filters.resourceType': '资源类型',
  'filters.language': '语言',
  'filters.stars': 'Stars',
  'filters.updated': '更新时间',
  'filters.license': '许可证',
  'filters.fork': 'Fork',
  'filters.archived': '归档状态',
  'filters.sort': '排序',
  'filters.updated7': '近 7 天',
  'filters.updated30': '近 30 天',
  'filters.updated90': '近 90 天',
  'filters.updated365': '近 1 年',
  'filters.forkExclude': '排除 Fork',
  'filters.forkInclude': '包含 Fork',
  'filters.forkOnly': '仅 Fork',
  'filters.archivedExclude': '排除归档',
  'filters.archivedInclude': '包含归档',
  'filters.archivedOnly': '仅归档',
  'filters.sortRelevance': '相关度',
  'filters.sortStars': 'Star 最多',
  'filters.sortPushed': '最近更新',
  'filters.sortName': '名称 A–Z',
  'filters.favorites': '我的收藏',
  'filters.reset': '重置筛选',

  'results.searching': '正在检索…',
  'results.total': '共 {total} 个项目',
  'results.range': '第 {start}–{end} 个 · 第 {page} / {pages} 页',
  'results.searchFor': ' · 搜索“{query}”',
  'results.lastSyncPrefix': '最近成功同步：',
  'results.seedSnapshot': '内置种子快照（{date}），尚未在线同步',
  'results.notSynced': '尚未同步',
  'results.lastAttempt': '最近尝试：{date}（{status}）',
  'results.retry': '重试',
  'results.loadingAria': '正在加载项目',
  'results.paginationAria': '分页',
  'results.prev': '上一页',
  'results.next': '下一页',
  'results.emptyCatalogTitle': '目录还是空的',
  'results.emptyMatchTitle': '没有找到匹配的项目',
  'results.emptyCatalogText': '点击“同步数据”从 GitHub 获取项目，或等待后台定时同步完成。',
  'results.emptyMatchText': '试试减少关键词、放宽筛选条件，或按 Star 数量排序浏览全部项目。',
  'results.clearFilters': '清空筛选条件',
  'results.syncNow': '立即同步数据',

  'footer.tagline': '免费开源 · 数据来自 GitHub 公共 API · 不托管、不执行、不测试任何第三方项目',
  'footer.storageUsage': '数据占用 {used} / 总预算 {budget}',
  'footer.database': '数据库 {usage}',
  'footer.dbUsage': '{db} / 软上限 {limit}',
  'footer.limit': '收录上限 {count} 个项目',
  'footer.localMode': '本地模式 · 仅本机可访问',
  'footer.serverMode': '服务器模式 · 远程安全访问',

  'sync.statusSuccess': '成功',
  'sync.statusPartial': '部分成功',
  'sync.statusFailed': '失败',
  'sync.statusRunning': '进行中',
  'sync.complete': '同步完成：新增 {new} 个，更新 {updated} 个',
  'sync.finished': '同步结束（{status}）{error}',
  'sync.started': '已开始同步 GitHub 项目，完成后会自动刷新列表',
  'sync.alreadyRunning': '已有同步任务正在运行',

  'maintenance.blocked': '存储仍超过预算：{reason}',
  'maintenance.warning': '维护完成（有提醒）：清理 {removed} 条记录，当前占用 {bytes}',
  'maintenance.success': '维护完成：清理 {removed} 条记录，当前占用 {bytes} / 预算 {budget}',
  'maintenance.reasonFallback': '请检查数据目录中的备份/日志等文件',

  'error.network': '无法连接到 OpenAtlas 服务，请确认程序仍在运行',
  'error.http': '请求失败（HTTP {status}）',
  'error.loadMeta': '读取元数据失败',
  'error.loadRepos': '加载项目失败',
  'error.favorite': '更新收藏失败',
  'error.startSync': '启动同步失败',
  'error.maintenance': '维护失败',
  'error.boot': '启动失败',
  'error.logout': '退出登录失败',
  'error.shutdown': '退出应用失败',
  'error.unauthorized': '登录状态已失效，请重新登录',
  'error.forbidden': '请求被拒绝，请检查访问地址与反向代理配置',
  'error.csrf': '页面状态已过期，请刷新后重试',
  'error.rateLimited': '请求过于频繁，请稍后重试',
  'error.storageBlocked': '存储空间已超过预算，已暂停写入',
  'error.syncRunning': '已有同步任务正在运行',
  'error.maintenanceRunning': '已有维护任务正在运行',

  'confirm.shutdownTitle': '退出 OpenAtlas？',
  'confirm.shutdownMessage': '退出后本机服务将安全停止，收藏与设置已保存在本机。退出完成后可关闭此浏览器页面。',
  'confirm.shutdownConfirm': '退出应用',
  'confirm.logoutTitle': '退出登录？',
  'confirm.logoutMessage': '将清除当前登录会话，下次访问需要重新输入管理员密码。',
  'confirm.logoutConfirm': '退出登录',
  'toast.dismiss': '关闭提示',
  'toast.favoriteAdded': '已收藏 {name}',
  'toast.favoriteRemoved': '已取消收藏 {name}',

  'repo.archived': '已归档',
  'repo.invalid': '已失效',
  'repo.invalidTitle': '上游仓库已不可访问；仅因收藏而保留',
  'repo.noDescription': '暂无项目简介',
  'repo.topicsAria': '主题标签',
  'repo.licenseTitle': '许可证: {license}',
  'repo.licenseOtherDesc': '其他许可证（GitHub 未识别为常见 SPDX 许可证）',
  'repo.licenseOther': '其他许可证',
  'repo.licenseUnknown': '许可未知（GitHub 未识别）',
  'repo.licenseUnknownShort': '未知',
  'repo.lastPush': '最近推送：{date}',
  'repo.lastReviewed': '最近复核：{date}',
  'repo.invalidatedAt': '上游已失效：{date}',
  'repo.favoriteAdd': '收藏',
  'repo.favoriteAdded': '已收藏',
  'repo.favoriteAddAria': '收藏 {name}',
  'repo.favoriteRemoveAria': '取消收藏 {name}',
  'repo.viewOnGitHub': '在 GitHub 查看',
  'repo.viewOnGitHubAria': '在 GitHub 查看 {name}',

  'time.unknown': '未知',
  'time.updatedUnknown': '更新时间未知',
  'time.updatedOn': '更新于 {date}',
} as const

export type MessageKey = keyof typeof zh

const en: Record<MessageKey, string> = {
  'app.title': 'OpenAtlas · Open-Source Project Atlas',
  'brand.sub': 'Open Source Atlas',
  'brand.homeAria': 'OpenAtlas home',
  'lang.switchAria': '切换到中文',
  'lang.button': '中文',

  'common.all': 'All',
  'common.any': 'Any',
  'common.cancel': 'Cancel',
  'common.confirm': 'Confirm',
  'common.processing': 'Working…',

  'boot.connecting': 'Connecting to the local service…',

  'auth.loginTitle': 'Sign in to OpenAtlas',
  'auth.loginSub': 'Server mode · For the deployer only',
  'auth.username': 'Username',
  'auth.password': 'Password',
  'auth.passwordPlaceholder': 'Enter the admin password',
  'auth.showPassword': 'Show password',
  'auth.hidePassword': 'Hide password',
  'auth.show': 'Show',
  'auth.hide': 'Hide',
  'auth.signingIn': 'Signing in…',
  'auth.wait': 'Wait {seconds}s',
  'auth.signIn': 'Sign in',
  'auth.note': 'OpenAtlas contains no online tracking or third-party resources. Sessions are kept in memory and require signing in again after a server restart.',
  'auth.error.required': 'Enter your username and password',
  'auth.error.busy': 'Too many login requests right now. Please try again shortly.',
  'auth.error.tooMany': 'Too many failed attempts. Try again in {seconds} seconds.',
  'auth.error.invalid': 'Incorrect username or password',
  'auth.error.localMode': 'Local mode is active. Please launch OpenAtlas from the desktop app.',
  'auth.error.generic': 'Sign-in failed. Please try again.',

  'local.title': 'Open OpenAtlas from the desktop app',
  'local.sub': 'Local mode requires a launch token',
  'local.hint': 'This page has no valid local session. Double-click OpenAtlas to start the app; it will open an authorized page automatically.',
  'local.checkAgain': 'Check again',
  'local.note': 'Local mode listens on 127.0.0.1 only and generates a new random token on every launch. Do not open this page from other devices.',

  'shutdown.shuttingTitle': 'Shutting down safely…',
  'shutdown.doneTitle': 'OpenAtlas has exited safely',
  'shutdown.shuttingText': 'Saving data and stopping the local service',
  'shutdown.doneText': 'The local service has stopped. You can close this browser tab.',

  'header.maintenanceBusy': 'Running maintenance…',
  'header.maintenance': 'Maintenance',
  'header.syncProgress': 'Syncing {done}/{total}',
  'header.syncBusyShort': 'Syncing…',
  'header.syncButton': 'Sync data',
  'header.syncButtonBusy': 'Syncing',
  'header.exitApp': 'Exit app',
  'header.signOut': 'Sign out',
  'header.syncAria': 'Sync progress',

  'storage.writeProtection': 'Write protection enabled: ',
  'storage.guardFallback': 'Storage usage exceeds the budget; writes and sync are paused. Run storage maintenance.',
  'storage.maintenanceNow': 'Run maintenance now',

  'hero.kicker': 'Free · Open source · Self-hosted',
  'hero.titleLead': 'Discover ',
  'hero.titleAccent': 'open-source projects worth using',
  'hero.sub': 'Explore GitHub projects across every domain plus AI ecosystem resources (MCP · Skill · Agent · Plugin · Prompt). Free offline search — no hosting or execution of third-party code.',

  'search.placeholder': 'Search project names, descriptions, languages, topics… (e.g. mcp server, robotics, kubernetes)',
  'search.aria': 'Search projects',
  'search.clear': 'Clear search',
  'search.submit': 'Search',
  'quick.label': 'Quick explore',

  'quick.mcp': 'MCP Servers',
  'quick.agent': 'AI Agents',
  'quick.robotics': 'Robotics',
  'quick.embedded': 'Embedded',
  'quick.systems': 'Systems & Networking',
  'quick.engineering': 'Engineering',
  'quick.gis': 'GIS & Mapping',
  'quick.devtools': 'Developer Tools',

  'filters.aria': 'Filters',
  'filters.categoriesAria': 'Categories',
  'filters.resourceType': 'Resource type',
  'filters.language': 'Language',
  'filters.stars': 'Stars',
  'filters.updated': 'Updated',
  'filters.license': 'License',
  'filters.fork': 'Fork',
  'filters.archived': 'Archived',
  'filters.sort': 'Sort',
  'filters.updated7': 'Last 7 days',
  'filters.updated30': 'Last 30 days',
  'filters.updated90': 'Last 90 days',
  'filters.updated365': 'Last year',
  'filters.forkExclude': 'Exclude forks',
  'filters.forkInclude': 'Include forks',
  'filters.forkOnly': 'Forks only',
  'filters.archivedExclude': 'Exclude archived',
  'filters.archivedInclude': 'Include archived',
  'filters.archivedOnly': 'Archived only',
  'filters.sortRelevance': 'Relevance',
  'filters.sortStars': 'Most stars',
  'filters.sortPushed': 'Recently updated',
  'filters.sortName': 'Name A–Z',
  'filters.favorites': 'Favorites',
  'filters.reset': 'Reset filters',

  'results.searching': 'Searching…',
  'results.total': '{total} projects',
  'results.range': 'Showing {start}–{end} · Page {page} of {pages}',
  'results.searchFor': ' · Search “{query}”',
  'results.lastSyncPrefix': 'Last successful sync: ',
  'results.seedSnapshot': 'Built-in snapshot ({date}), not synced online yet',
  'results.notSynced': 'Not synced yet',
  'results.lastAttempt': 'Last attempt: {date} ({status})',
  'results.retry': 'Retry',
  'results.loadingAria': 'Loading projects',
  'results.paginationAria': 'Pagination',
  'results.prev': 'Previous',
  'results.next': 'Next',
  'results.emptyCatalogTitle': 'Catalog is empty',
  'results.emptyMatchTitle': 'No matching projects',
  'results.emptyCatalogText': 'Click “Sync data” to fetch projects from GitHub, or wait for the scheduled sync to finish.',
  'results.emptyMatchText': 'Try fewer keywords, broader filters, or sort by stars to browse all projects.',
  'results.clearFilters': 'Clear filters',
  'results.syncNow': 'Sync now',

  'footer.tagline': 'Free & open source · Data from the public GitHub API · Does not host, execute, or test third-party projects',
  'footer.storageUsage': 'Data used {used} / budget {budget}',
  'footer.database': 'Database {usage}',
  'footer.dbUsage': '{db} / soft limit {limit}',
  'footer.limit': 'Catalog limit {count} projects',
  'footer.localMode': 'Local mode · This device only',
  'footer.serverMode': 'Server mode · Secure remote access',

  'sync.statusSuccess': 'Success',
  'sync.statusPartial': 'Partial',
  'sync.statusFailed': 'Failed',
  'sync.statusRunning': 'Running',
  'sync.complete': 'Sync complete: {new} new, {updated} updated',
  'sync.finished': 'Sync finished ({status}){error}',
  'sync.started': 'Started syncing GitHub projects. The list refreshes automatically when finished.',
  'sync.alreadyRunning': 'A sync is already running',

  'maintenance.blocked': 'Storage still exceeds the budget: {reason}',
  'maintenance.warning': 'Maintenance finished with warnings: removed {removed} records, currently using {bytes}',
  'maintenance.success': 'Maintenance complete: removed {removed} records, using {bytes} of {budget}',
  'maintenance.reasonFallback': 'Check backups and logs in the data directory',

  'error.network': 'Cannot connect to the OpenAtlas service. Make sure the app is still running.',
  'error.http': 'Request failed (HTTP {status})',
  'error.loadMeta': 'Failed to load metadata',
  'error.loadRepos': 'Failed to load projects',
  'error.favorite': 'Failed to update favorites',
  'error.startSync': 'Failed to start sync',
  'error.maintenance': 'Maintenance failed',
  'error.boot': 'Failed to start',
  'error.logout': 'Failed to sign out',
  'error.shutdown': 'Failed to exit the app',
  'error.unauthorized': 'Your session has expired. Please sign in again.',
  'error.forbidden': 'Request rejected. Check the host and reverse-proxy configuration.',
  'error.csrf': 'Page state expired. Refresh and try again.',
  'error.rateLimited': 'Too many requests. Please try again later.',
  'error.storageBlocked': 'Storage exceeds the budget; writes are paused.',
  'error.syncRunning': 'A sync is already running.',
  'error.maintenanceRunning': 'Maintenance is already running.',

  'confirm.shutdownTitle': 'Exit OpenAtlas?',
  'confirm.shutdownMessage': 'The local service will stop safely. Favorites and settings are already saved on this device. You can close this browser tab after it exits.',
  'confirm.shutdownConfirm': 'Exit app',
  'confirm.logoutTitle': 'Sign out?',
  'confirm.logoutMessage': 'Your current session will be cleared. You will need to enter the admin password again next time.',
  'confirm.logoutConfirm': 'Sign out',
  'toast.dismiss': 'Dismiss notification',
  'toast.favoriteAdded': 'Added {name} to favorites',
  'toast.favoriteRemoved': 'Removed {name} from favorites',

  'repo.archived': 'Archived',
  'repo.invalid': 'Unavailable',
  'repo.invalidTitle': 'The upstream repository is unavailable; kept because it is a favorite',
  'repo.noDescription': 'No description available',
  'repo.topicsAria': 'Topics',
  'repo.licenseTitle': 'License: {license}',
  'repo.licenseOtherDesc': 'Other license (not recognized as a common SPDX license by GitHub)',
  'repo.licenseOther': 'Other license',
  'repo.licenseUnknown': 'Unknown (not detected by GitHub)',
  'repo.licenseUnknownShort': 'Unknown',
  'repo.lastPush': 'Last push: {date}',
  'repo.lastReviewed': 'Last reviewed: {date}',
  'repo.invalidatedAt': 'Unavailable upstream: {date}',
  'repo.favoriteAdd': 'Favorite',
  'repo.favoriteAdded': 'Favorited',
  'repo.favoriteAddAria': 'Add {name} to favorites',
  'repo.favoriteRemoveAria': 'Remove {name} from favorites',
  'repo.viewOnGitHub': 'View on GitHub',
  'repo.viewOnGitHubAria': 'View {name} on GitHub',

  'time.unknown': 'Unknown',
  'time.updatedUnknown': 'Update time unknown',
  'time.updatedOn': 'Updated {date}',
}

const messages: Record<Locale, Record<MessageKey, string>> = { zh, en }

function detectLocale(): Locale {
  try {
    const saved = window.localStorage.getItem(STORAGE_KEY)
    if (saved === 'zh' || saved === 'en') return saved
  } catch {
    // localStorage may be unavailable in hardened browser contexts
  }
  const list = navigator.languages && navigator.languages.length ? navigator.languages : [navigator.language || 'en']
  return (list[0] || '').toLowerCase().startsWith('zh') ? 'zh' : 'en'
}

function applyDocumentLocale(loc: Locale): void {
  if (typeof document !== 'undefined') {
    document.documentElement.lang = loc === 'zh' ? 'zh-CN' : 'en'
  }
}

export const locale = ref<Locale>(detectLocale())
applyDocumentLocale(locale.value)

export function setLocale(next: Locale): void {
  locale.value = next
  applyDocumentLocale(next)
  try {
    window.localStorage.setItem(STORAGE_KEY, next)
  } catch {
    // ignore persistence failures
  }
}

export function toggleLocale(): void {
  setLocale(locale.value === 'zh' ? 'en' : 'zh')
}

export function t(key: MessageKey, vars?: Record<string, string | number>): string {
  let s = messages[locale.value][key] ?? messages.zh[key] ?? key
  if (vars) {
    for (const [k, v] of Object.entries(vars)) {
      s = s.split(`{${k}}`).join(String(v))
    }
  }
  return s
}

const CATEGORY_EN: Record<string, string> = {
  ai: 'AI & Agents',
  devtools: 'Developer Tools',
  web: 'Web & Frontend',
  infra: 'Infrastructure & Cloud Native',
  data: 'Data & Databases',
  security: 'Security & Privacy',
  mobile: 'Mobile & Desktop',
  automation: 'Automation & Productivity',
  robotics: 'Robotics & ROS',
  embedded: 'Embedded & Electronics',
  systems: 'Systems & Networking',
  games: 'Games & Graphics',
  engineering: 'Industrial & Engineering',
  gis: 'GIS & Mapping',
  media: 'Media & Design',
  science: 'Science & Education',
  health: 'Healthcare & Health',
  finance: 'Fintech',
  other: 'Other Projects',
}

const RESOURCE_TYPE_EN: Record<string, string> = {
  mcp: 'MCP Server',
  skill: 'Skill',
  agent: 'AI Agent',
  plugin: 'Plugin',
  prompt: 'Prompt',
  project: 'Public Project',
}

export function categoryText(value: string, fallback = ''): string {
  if (locale.value === 'en') return CATEGORY_EN[value] ?? (fallback || value || 'Other Projects')
  return fallback || value || '其他项目'
}

export function resourceTypeText(value: string, fallback = ''): string {
  if (locale.value === 'en') return RESOURCE_TYPE_EN[value] ?? (fallback || value || 'Public Project')
  return fallback || value || '公开项目'
}

export function licenseFacetText(value: string, fallback = ''): string {
  if (value === 'unknown') return t('repo.licenseUnknown')
  if (value.toLowerCase() === 'other') return t('repo.licenseOther')
  return fallback || value
}

const ERROR_CODE_KEYS: Record<string, MessageKey> = {
  network_error: 'error.network',
  unauthenticated: 'error.unauthorized',
  forbidden_origin: 'error.forbidden',
  forbidden_host: 'error.forbidden',
  csrf_invalid: 'error.csrf',
  invalid_csrf: 'error.csrf',
  rate_limited: 'error.rateLimited',
  login_rate_limited: 'error.rateLimited',
  storage_blocked: 'error.storageBlocked',
  sync_running: 'error.syncRunning',
  maintenance_running: 'error.maintenanceRunning',
}

/**
 * Localized message for an API/unexpected error. Known machine codes are
 * translated; in English mode unknown server messages fall back to a localized
 * generic message instead of leaking a Chinese-only server string.
 */
export function errorText(err: unknown, fallbackKey: MessageKey): string {
  if (err && typeof err === 'object') {
    const e = err as { code?: string; message?: string; status?: number }
    if (e.code && ERROR_CODE_KEYS[e.code]) return t(ERROR_CODE_KEYS[e.code])
    if (locale.value === 'zh' && e.message) return e.message
    if (e.code === 'http_error' && e.status) return t('error.http', { status: e.status })
  }
  return t(fallbackKey)
}