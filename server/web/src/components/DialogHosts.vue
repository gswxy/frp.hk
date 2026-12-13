<script setup lang="ts">
/*
 * Renders the global confirm and prompt dialogs driven by lib/dialogs.ts.
 */
import { nextTick, ref, watch } from 'vue'

import { t } from '@/i18n'
import { confirmState, promptState, settleConfirm, settlePrompt, submitPrompt } from '@/lib/dialogs'
import AppIcon from './AppIcon.vue'
import BaseModal from './BaseModal.vue'

const promptInput = ref<HTMLInputElement | null>(null)

watch(
  () => promptState.open,
  async (open) => {
    if (open) {
      await nextTick()
      promptInput.value?.focus()
      promptInput.value?.select()
    }
  }
)

function onPromptKey(e: KeyboardEvent): void {
  if (e.key === 'Enter') {
    e.preventDefault()
    submitPrompt()
  }
}
</script>

<template>
  <!-- confirm -->
  <BaseModal :open="confirmState.open" :title="confirmState.title" :tier="140" :persistent="true">
    <div class="confirm-body">
      <div class="confirm-icon" :class="confirmState.danger ? 'danger' : 'info'">
        <AppIcon :name="confirmState.danger ? 'warning' : 'info'" :size="22" />
      </div>
      <p class="confirm-text">{{ confirmState.text }}</p>
    </div>
    <template #footer>
      <button class="btn" type="button" @click="settleConfirm(false)">
        {{ confirmState.cancelLabel }}
      </button>
      <button
        class="btn"
        :class="confirmState.danger ? 'btn-danger' : 'btn-primary'"
        type="button"
        data-autofocus
        @click="settleConfirm(true)"
      >
        {{ confirmState.confirmLabel }}
      </button>
    </template>
  </BaseModal>

  <!-- prompt -->
  <BaseModal :open="promptState.open" :title="promptState.title" :tier="140" :persistent="true">
    <form class="prompt-form" @submit.prevent="submitPrompt">
      <div class="field">
        <label :for="'prompt-input'">{{ promptState.label }}</label>
        <input
          id="prompt-input"
          ref="promptInput"
          v-model="promptState.value"
          class="input"
          type="text"
          :placeholder="promptState.placeholder"
          :maxlength="promptState.maxLength"
          :aria-invalid="promptState.error ? 'true' : undefined"
          @keydown="onPromptKey"
        />
        <p v-if="promptState.error" class="hint hint-danger">{{ promptState.error }}</p>
        <p v-else-if="promptState.hint" class="hint">{{ promptState.hint }}</p>
      </div>
      <div class="prompt-actions">
        <button class="btn" type="button" @click="settlePrompt(null)">
          {{ t('common.cancel') }}
        </button>
        <button class="btn btn-primary" type="submit">{{ promptState.confirmLabel }}</button>
      </div>
    </form>
  </BaseModal>
</template>

<style scoped>
.confirm-body {
  display: flex;
  gap: 14px;
  align-items: flex-start;
}

.confirm-icon {
  width: 42px;
  height: 42px;
  border-radius: 12px;
  display: grid;
  place-items: center;
  flex: none;
}

.confirm-icon.danger {
  background: var(--danger-soft);
  color: var(--danger);
}

.confirm-icon.info {
  background: var(--primary-soft);
  color: var(--primary);
}

.confirm-text {
  font-size: 13.5px;
  color: var(--text-2);
  line-height: 1.65;
  padding-top: 8px;
  word-break: break-word;
}

.prompt-form {
  display: flex;
  flex-direction: column;
  gap: 18px;
}

.prompt-actions {
  display: flex;
  justify-content: flex-end;
  gap: 10px;
}
</style>
