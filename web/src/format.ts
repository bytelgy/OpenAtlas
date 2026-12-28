import { locale } from './i18n'

export function formatCompact(n: number): string {
  if (!Number.isFinite(n) || n < 0) return '0'
  if (n < 1000) return String(Math.round(n))
  if (n < 1_000_000) {
    const v = n / 1000
    return `${v >= 100 ? v.toFixed(0) : v.toFixed(1).replace(/\.0$/, '')}k`
  }
  const v = n / 1_000_000
  return `${v.toFixed(1).replace(/\.0$/, '')}m`
}

export function formatDate(iso: string): string {
  if (!iso) return locale.value === 'en' ? 'Unknown' : '未知'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return locale.value === 'en' ? 'Unknown' : '未知'
  const y = d.getFullYear()
  const m = String(d.getMonth() + 1).padStart(2, '0')
  const day = String(d.getDate()).padStart(2, '0')
  return `${y}-${m}-${day}`
}

export function formatDateTime(iso: string): string {
  if (!iso) return locale.value === 'en' ? 'Unknown' : '未知'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return locale.value === 'en' ? 'Unknown' : '未知'
  return `${formatDate(iso)} ${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`
}

export function formatRelative(iso: string, now: Date = new Date()): string {
  if (!iso) return locale.value === 'en' ? 'Update time unknown' : '更新时间未知'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return locale.value === 'en' ? 'Update time unknown' : '更新时间未知'
  const diff = now.getTime() - d.getTime()
  if (diff < 0) return locale.value === 'en' ? `Updated ${formatDate(iso)}` : `更新于 ${formatDate(iso)}`
  const mins = Math.floor(diff / 60000)
  const hours = Math.floor(mins / 60)
  const days = Math.floor(hours / 24)
  if (locale.value === 'en') {
    const rtf = new Intl.RelativeTimeFormat('en', { numeric: 'auto' })
    if (mins < 1) return 'Updated just now'
    if (mins < 60) return `Updated ${rtf.format(-mins, 'minute')}`
    if (hours < 24) return `Updated ${rtf.format(-hours, 'hour')}`
    if (days < 30) return `Updated ${rtf.format(-days, 'day')}`
    const months = Math.floor(days / 30)
    if (months < 12) return `Updated ${rtf.format(-months, 'month')}`
    return `Updated ${rtf.format(-Math.floor(days / 365), 'year')}`
  }
  if (mins < 1) return '刚刚更新'
  if (mins < 60) return `${mins} 分钟前更新`
  if (hours < 24) return `${hours} 小时前更新`
  if (days < 30) return `${days} 天前更新`
  const months = Math.floor(days / 30)
  if (months < 12) return `${months} 个月前更新`
  return `${Math.floor(days / 365)} 年前更新`
}

export function formatBytes(n: number): string {
  if (!Number.isFinite(n) || n <= 0) return '0 B'
  if (n < 1024) return `${n} B`
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`
  return `${(n / (1024 * 1024)).toFixed(1)} MB`
}

export function hashString(s: string): number {
  let h = 0
  for (let i = 0; i < s.length; i++) {
    h = (h * 31 + s.charCodeAt(i)) >>> 0
  }
  return h
}

export function avatarGradient(owner: string): string {
  const hue = hashString(owner.toLowerCase()) % 360
  return `linear-gradient(135deg, hsl(${hue} 72% 56%), hsl(${(hue + 42) % 360} 72% 42%))`
}

const LANG_COLORS = [
  '#2563eb', '#7c3aed', '#db2777', '#ea580c', '#ca8a04', '#16a34a', '#0d9488', '#0891b2', '#4f46e5', '#9333ea', '#be123c',
]

export function languageColor(lang: string): string {
  return LANG_COLORS[hashString(lang.toLowerCase()) % LANG_COLORS.length]
}

export function initialOf(s: string): string {
  const t = (s || '?').trim()
  return (t[0] ?? '?').toUpperCase()
}