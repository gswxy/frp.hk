/*
 * Theme store: light / dark / follow-system, persisted.
 * The resolved theme is pinned on <html data-theme> — the same key and
 * resolution logic as public/theme-boot.js, which runs before first paint.
 */

import { ref, watch } from 'vue'

export type ThemeMode = 'light' | 'dark' | 'system'

const STORAGE_KEY = 'frphk.theme'

const mode = ref<ThemeMode>(readStored())

function readStored(): ThemeMode {
  try {
    const saved = localStorage.getItem(STORAGE_KEY)
    if (saved === 'light' || saved === 'dark' || saved === 'system') return saved
  } catch {
    /* storage unavailable */
  }
  return 'system'
}

function systemPrefersDark(): boolean {
  return (
    typeof window !== 'undefined' &&
    !!window.matchMedia &&
    window.matchMedia('(prefers-color-scheme: dark)').matches
  )
}

function resolvedDark(m: ThemeMode): boolean {
  return m === 'dark' || (m === 'system' && systemPrefersDark())
}

function apply(): void {
  if (typeof document === 'undefined') return
  document.documentElement.setAttribute(
    'data-theme',
    resolvedDark(mode.value) ? 'dark' : 'light'
  )
}

export function getThemeMode(): ThemeMode {
  return mode.value
}

export function setTheme(next: ThemeMode): void {
  mode.value = next
  try {
    localStorage.setItem(STORAGE_KEY, next)
  } catch {
    /* storage unavailable */
  }
  apply()
}

/** Wire up reactivity; call once at startup. */
export function initTheme(): void {
  apply()
  if (typeof window !== 'undefined' && window.matchMedia) {
    window
      .matchMedia('(prefers-color-scheme: dark)')
      .addEventListener('change', () => {
        if (mode.value === 'system') apply()
      })
  }
  watch(mode, apply)
}
