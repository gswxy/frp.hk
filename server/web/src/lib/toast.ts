/*
 * Toast notifications: a tiny reactive list plus helper factories.
 */

import { ref } from 'vue'

import { errText, t } from '@/i18n'
import { ApiError } from '@/api/client'

export interface ToastItem {
  id: number
  kind: 'success' | 'error'
  text: string
  /** Technical detail, rendered small under the main text. */
  detail?: string
}

const items = ref<ToastItem[]>([])
let seq = 0

export function useToasts() {
  return items
}

export function dismissToast(id: number): void {
  const idx = items.value.findIndex((x) => x.id === id)
  if (idx >= 0) items.value.splice(idx, 1)
}

export function pushToast(
  kind: 'success' | 'error',
  text: string,
  detail?: string,
  timeoutMs?: number
): void {
  const id = ++seq
  items.value.push({ id, kind, text, detail: detail || undefined })
  const ttl = timeoutMs ?? (kind === 'error' ? 6500 : 3800)
  window.setTimeout(() => dismissToast(id), ttl)
}

export function toastSuccess(text: string): void {
  pushToast('success', text)
}

/**
 * Map any thrown error to a localized toast. ApiError uses the stable code;
 * the technical message is kept as expandable detail only.
 */
export function toastError(e: unknown, fallbackText?: string): void {
  if (e instanceof ApiError) {
    pushToast('error', errText(e.code), e.detail)
    return
  }
  pushToast('error', fallbackText ?? t('toast.operationFailed'))
}
