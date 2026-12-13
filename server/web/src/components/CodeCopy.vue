<script setup lang="ts">
/*
 * Copyable one-line code / command block.
 */
import { ref } from 'vue'

import { copyText } from '@/lib/clipboard'
import { toastSuccess } from '@/lib/toast'
import { t } from '@/i18n'
import AppIcon from './AppIcon.vue'

const props = defineProps<{
  text: string
  /** toast text key when copied; omit for silent copy */
  toastKey?: 'toast.enrollCopied' | 'toast.addressCopied' | 'toast.tokenCopied' | 'toast.secretCopied' | 'common.copied'
  testId?: string
}>()

const copied = ref(false)
let timer = 0

async function copy(): Promise<void> {
  const ok = await copyText(props.text)
  if (!ok) return
  copied.value = true
  if (timer) window.clearTimeout(timer)
  timer = window.setTimeout(() => (copied.value = false), 1600)
  if (props.toastKey) {
    toastSuccess(props.toastKey === 'common.copied' ? t('common.copied') : t(props.toastKey))
  }
}
</script>

<template>
  <div class="codeblock">
    <code :data-testid="testId">{{ text }}</code>
    <button
      class="codeblock-copy"
      type="button"
      :aria-label="t('a11y.copyToClipboard')"
      @click="copy"
    >
      <AppIcon :name="copied ? 'check' : 'copy'" :size="14" />
      <span>{{ copied ? t('common.copied') : t('common.copy') }}</span>
    </button>
  </div>
</template>
