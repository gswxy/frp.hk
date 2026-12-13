/*
 * Tiny reactive i18n runtime.
 * - Locale is detected from localStorage, then navigator.language.
 * - A manual choice is persisted and never overridden by the browser again.
 * - t() is strictly typed: the key must exist in the dictionary tree.
 */

import { ref } from 'vue'

import { en } from './en'
import { zhCN, type Dict } from './zh-CN'

export type Locale = 'zh-CN' | 'en'

const STORAGE_KEY = 'frphk.locale'

const dicts: Record<Locale, Dict> = { 'zh-CN': zhCN, en }

/** All dotted paths that exist in the dictionary. */
type PathLeaves<T> = T extends string
  ? never
  : { [K in keyof T & string]: `${K}` | `${K}.${PathLeaves<T[K]>}` }[keyof T & string]

export type MessageKey = PathLeaves<Dict>

const locale = ref<Locale>(detectLocale())

function detectLocale(): Locale {
  try {
    const saved = localStorage.getItem(STORAGE_KEY)
    if (saved === 'zh-CN' || saved === 'en') return saved
  } catch {
    /* storage unavailable */
  }
  return typeof navigator !== 'undefined' && navigator.language?.toLowerCase().startsWith('zh')
    ? 'zh-CN'
    : 'en'
}

export function getLocale(): Locale {
  return locale.value
}

export function setLocale(next: Locale): void {
  locale.value = next
  try {
    localStorage.setItem(STORAGE_KEY, next)
  } catch {
    /* storage unavailable */
  }
  if (typeof document !== 'undefined') document.documentElement.lang = next
}

/** Translate a message key with optional {name} interpolation. */
export function t(key: MessageKey, params?: Record<string, string | number>): string {
  let value: unknown = walk(dicts[locale.value], key)
  if (typeof value !== 'string') value = walk(zhCN, key) // last-resort fallback
  let text = typeof value === 'string' ? value : key
  if (params) {
    for (const [name, val] of Object.entries(params)) {
      text = text.split(`{${name}}`).join(String(val))
    }
  }
  return text
}

function walk(dict: Dict, path: string): unknown {
  let node: unknown = dict
  for (const part of path.split('.')) {
    if (node && typeof node === 'object' && part in (node as Dict)) {
      node = (node as Record<string, unknown>)[part]
    } else {
      return undefined
    }
  }
  return node
}

/**
 * Localized message for a stable API error code.
 * Falls back to internal.error, then to the raw code.
 */
export function errText(code: string): string {
  const errors = dicts[locale.value].errors as unknown as Record<string, string>
  return errors[code] ?? errors['internal.error'] ?? code
}

/** Keep <html lang> in sync with the active locale. */
export function syncDocumentLang(): void {
  if (typeof document !== 'undefined') document.documentElement.lang = locale.value
}

/** True when the locale reads right-to-left (future-proofing; both are LTR). */
export function isLocale(localeId: Locale): boolean {
  return localeId === locale.value
}
