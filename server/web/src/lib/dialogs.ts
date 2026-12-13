/*
 * Promise-based confirm and single-input prompt dialogs.
 * A host component (DialogHosts.vue) renders them globally.
 */

import { reactive } from 'vue'

import { t } from '@/i18n'

export interface ConfirmOptions {
  title: string
  text: string
  confirmLabel?: string
  cancelLabel?: string
  danger?: boolean
}

interface ConfirmState extends Required<Omit<ConfirmOptions, 'confirmLabel' | 'cancelLabel'>> {
  open: boolean
  confirmLabel: string
  cancelLabel: string
  resolve: ((ok: boolean) => void) | null
}

export const confirmState = reactive<ConfirmState>({
  open: false,
  title: '',
  text: '',
  danger: false,
  confirmLabel: '',
  cancelLabel: '',
  resolve: null,
})

export function confirmAction(opts: ConfirmOptions): Promise<boolean> {
  // A second confirm() while one is open resolves the first as cancelled.
  if (confirmState.resolve) confirmState.resolve(false)
  return new Promise((resolve) => {
    confirmState.open = true
    confirmState.title = opts.title
    confirmState.text = opts.text
    confirmState.danger = opts.danger ?? false
    confirmState.confirmLabel = opts.confirmLabel ?? t('common.confirm')
    confirmState.cancelLabel = opts.cancelLabel ?? t('common.cancel')
    confirmState.resolve = resolve
  })
}

export function settleConfirm(ok: boolean): void {
  confirmState.open = false
  const resolve = confirmState.resolve
  confirmState.resolve = null
  if (resolve) resolve(ok)
}

export interface PromptOptions {
  title: string
  label: string
  placeholder?: string
  initialValue?: string
  hint?: string
  confirmLabel?: string
  maxLength?: number
  validate?: (value: string) => string | null
}

interface PromptState {
  open: boolean
  title: string
  label: string
  placeholder: string
  value: string
  hint: string
  confirmLabel: string
  maxLength: number
  error: string
  validate: ((value: string) => string | null) | null
  resolve: ((value: string | null) => void) | null
}

export const promptState = reactive<PromptState>({
  open: false,
  title: '',
  label: '',
  placeholder: '',
  value: '',
  hint: '',
  confirmLabel: '',
  maxLength: 64,
  error: '',
  validate: null,
  resolve: null,
})

export function promptText(opts: PromptOptions): Promise<string | null> {
  if (promptState.resolve) promptState.resolve(null)
  return new Promise((resolve) => {
    promptState.open = true
    promptState.title = opts.title
    promptState.label = opts.label
    promptState.placeholder = opts.placeholder ?? ''
    promptState.value = opts.initialValue ?? ''
    promptState.hint = opts.hint ?? ''
    promptState.confirmLabel = opts.confirmLabel ?? t('common.save')
    promptState.maxLength = opts.maxLength ?? 64
    promptState.error = ''
    promptState.validate = opts.validate ?? null
    promptState.resolve = resolve
  })
}

export function settlePrompt(value: string | null): void {
  promptState.open = false
  const resolve = promptState.resolve
  promptState.resolve = null
  if (resolve) resolve(value)
}

export function submitPrompt(): void {
  const value = promptState.value.trim()
  const err = promptState.validate ? promptState.validate(value) : null
  if (err) {
    promptState.error = err
    return
  }
  settlePrompt(value)
}
