/*
 * Locale-aware formatting: numbers, byte sizes, relative and absolute time.
 * Each language gets its own Intl conventions (e.g. “3 分钟前” vs “3 minutes ago”).
 */

import { getLocale } from '@/i18n'
import { t } from '@/i18n'

const numFmtCache = new Map<string, Intl.NumberFormat>()

function numFmt(options: Intl.NumberFormatOptions): Intl.NumberFormat {
  const key = getLocale() + JSON.stringify(options)
  let fmt = numFmtCache.get(key)
  if (!fmt) {
    fmt = new Intl.NumberFormat(getLocale(), options)
    numFmtCache.set(key, fmt)
  }
  return fmt
}

/** 1234567 -> “1.2 MB” style, binary units as commonly displayed. */
export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes < 0) return '—'
  const units = ['B', 'KB', 'MB', 'GB', 'TB', 'PB']
  let value = bytes
  let unit = 0
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024
    unit += 1
  }
  if (unit === 0) return `${Math.round(value)} ${units[0]}`
  return `${numFmt({ maximumFractionDigits: 1 }).format(value)} ${units[unit]}`
}

export function formatNumber(value: number): string {
  if (!Number.isFinite(value)) return '—'
  return numFmt({}).format(value)
}

export function formatMs(ms: number): string {
  return numFmt({}).format(ms)
}

/** Absolute date+time, e.g. “2026/12/13 20:05” */
export function formatDateTime(unixSeconds: number): string {
  if (!unixSeconds) return '—'
  return new Intl.DateTimeFormat(getLocale(), {
    dateStyle: 'medium',
    timeStyle: 'short',
  }).format(new Date(unixSeconds * 1000))
}

/** “刚刚 / 3 分钟前 / 2 小时前 / 5 天前”, or an absolute date beyond a week. */
export function formatRelative(unixSeconds: number, nowSeconds = Date.now() / 1000): string {
  if (!unixSeconds) return t('common.never')
  const diff = nowSeconds - unixSeconds
  const rtf = new Intl.RelativeTimeFormat(getLocale(), { numeric: 'auto' })
  if (Math.abs(diff) < 10) return t('time.justNow')
  if (diff < 60) return rtf.format(-Math.round(diff), 'second')
  if (diff < 3600) return rtf.format(-Math.round(diff / 60), 'minute')
  if (diff < 86400) return rtf.format(-Math.round(diff / 3600), 'hour')
  if (diff < 7 * 86400) return rtf.format(-Math.round(diff / 86400), 'day')
  return formatDateTime(unixSeconds)
}

/** mm:ss countdown for enroll token expiry. */
export function formatCountdown(unixSeconds: number, nowMs = Date.now()): string {
  const remain = Math.max(0, Math.floor(unixSeconds - nowMs / 1000))
  const m = Math.floor(remain / 60)
  const s = remain % 60
  return `${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}`
}
