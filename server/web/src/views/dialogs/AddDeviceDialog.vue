<script setup lang="ts">
import { computed, ref, watch, onUnmounted } from 'vue'

import type { EnrollTokenView } from '@/api/types'
import { apiCreateEnrollToken as requestToken } from '@/api/client'
import AppIcon from '@/components/AppIcon.vue'
import BaseModal from '@/components/BaseModal.vue'
import CodeCopy from '@/components/CodeCopy.vue'
import { enrollCommand } from '@/lib/enroll'
import { formatCountdown } from '@/lib/format'
import { refreshServerInfo, store } from '@/lib/store'
import { toastError } from '@/lib/toast'
import { t } from '@/i18n'

const props = defineProps<{ open: boolean }>()
const emit = defineEmits<{ (e: 'update:open', value: boolean): void }>()

/** Writable computed bound to the parent's v-model:open. */
const open = computed({
  get: () => props.open,
  set: (value: boolean) => emit('update:open', value),
})

const loading = ref(false)
const token = ref<EnrollTokenView | null>(null)
const tab = ref<'shell' | 'powershell'>('shell')
const now = ref(Date.now())

let ticker = 0

watch(open, async (isOpen) => {
  window.clearInterval(ticker)
  if (isOpen) {
    if (!store.serverInfo) await refreshServerInfo()
    await generate()
    ticker = window.setInterval(() => (now.value = Date.now()), 1000)
  }
})

onUnmounted(() => window.clearInterval(ticker))

async function generate(): Promise<void> {
  loading.value = true
  try {
    token.value = await requestToken()
  } catch (e) {
    toastError(e)
    open.value = false
  } finally {
    loading.value = false
  }
}

const expired = computed(
  () => !!token.value && token.value.expires_at <= Math.floor(now.value / 1000)
)

const command = computed(() =>
  token.value
    ? enrollCommand({
        serverInfo: store.serverInfo,
        fingerprint: store.fingerprint,
        token: token.value.token,
      })
    : ''
)

const countdown = computed(() =>
  token.value ? formatCountdown(token.value.expires_at, now.value) : ''
)

const tabs = computed(() => [
  { id: 'shell' as const, label: t('enroll.tabShell') },
  { id: 'powershell' as const, label: t('enroll.tabPowershell') },
])
</script>

<template>
  <BaseModal v-model:open="open" :title="t('enroll.title')" :wide="false">
    <div class="enroll">
      <p class="desc">{{ t('enroll.subtitle') }}</p>

      <div v-if="loading && !token" class="loading">
        <span class="spinner" aria-hidden="true" />
      </div>

      <template v-else-if="token">
        <div class="token-row">
          <div class="field token-field">
            <label>{{ t('enroll.tokenLabel') }}</label>
            <CodeCopy :text="token.token" toast-key="toast.tokenCopied" test-id="enroll-token" />
          </div>
          <div class="ttl" :class="{ expired }">
            <AppIcon :name="expired ? 'warning' : 'clock'" :size="14" />
            <span v-if="expired">{{ t('enroll.expired') }}</span>
            <span v-else>{{ t('enroll.expiresCountdown', { time: countdown }) }}</span>
          </div>
        </div>

        <div class="field">
          <label>{{ t('enroll.commandLabel') }}</label>
          <div class="seg tabs" role="tablist">
            <button
              v-for="item in tabs"
              :key="item.id"
              type="button"
              role="tab"
              :aria-selected="tab === item.id"
              :aria-pressed="tab === item.id"
              @click="tab = item.id"
            >
              {{ item.label }}
            </button>
          </div>
          <CodeCopy :text="command" toast-key="toast.enrollCopied" test-id="enroll-command" />
          <p class="hint">{{ t('enroll.commandHint') }}</p>
        </div>

        <ul class="notes">
          <li>
            <AppIcon name="info" :size="13" />
            {{ t('enroll.noteOnce') }}
          </li>
          <li>
            <AppIcon name="info" :size="13" />
            {{ t('enroll.noteTtl') }}
          </li>
        </ul>
      </template>
    </div>

    <template #footer>
      <button class="btn" type="button" @click="open = false">{{ t('common.close') }}</button>
      <button
        class="btn btn-primary"
        type="button"
        :disabled="loading"
        @click="generate"
      >
        <AppIcon name="refresh" :size="14" />
        {{ loading ? t('enroll.generating') : t('enroll.regenerate') }}
      </button>
    </template>
  </BaseModal>
</template>

<style scoped>
.enroll {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.desc {
  font-size: 13px;
  color: var(--text-2);
  line-height: 1.65;
  margin-top: -4px;
}

.loading {
  display: grid;
  place-items: center;
  padding: 30px;
}

.token-row {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.token-field > label {
  display: block;
  font-size: 13px;
  font-weight: 500;
  color: var(--text-2);
  margin-bottom: 6px;
}

.ttl {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 12.5px;
  color: var(--warning);
  font-variant-numeric: tabular-nums;
}

.ttl.expired {
  color: var(--danger);
}

.field {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.field > label {
  font-size: 13px;
  font-weight: 500;
  color: var(--text-2);
}

.tabs {
  align-self: flex-start;
}

.notes {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.notes li {
  display: flex;
  align-items: center;
  gap: 7px;
  font-size: 12.5px;
  color: var(--text-3);
}

.notes li svg {
  flex: none;
  opacity: 0.8;
}
</style>
