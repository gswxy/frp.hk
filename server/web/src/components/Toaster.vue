<script setup lang="ts">
/*
 * Global toast renderer (top center, aria-live).
 */
import { t } from '@/i18n'
import { dismissToast, useToasts } from '@/lib/toast'
import AppIcon from './AppIcon.vue'

const toasts = useToasts()
</script>

<template>
  <Teleport to="body">
    <div class="toaster" aria-live="polite">
      <TransitionGroup name="toast">
        <div
          v-for="item in toasts"
          :key="item.id"
          class="toast"
          :class="`toast-${item.kind}`"
          role="status"
          @click="dismissToast(item.id)"
        >
          <AppIcon :name="item.kind === 'success' ? 'check-circle' : 'warning'" :size="16" />
          <div class="texts">
            <span class="text">{{ item.text }}</span>
            <span v-if="item.detail" class="detail">{{ item.detail }}</span>
          </div>
          <button class="dismiss" type="button" :aria-label="t('a11y.dismissToast')">
            <AppIcon name="close" :size="13" />
          </button>
        </div>
      </TransitionGroup>
    </div>
  </Teleport>
</template>

<style scoped>
.toaster {
  position: fixed;
  top: 18px;
  left: 50%;
  transform: translateX(-50%);
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 8px;
  z-index: 300;
  width: min(480px, calc(100vw - 32px));
  pointer-events: none;
}

.toast {
  pointer-events: auto;
  display: flex;
  align-items: flex-start;
  gap: 10px;
  width: 100%;
  padding: 11px 12px;
  border-radius: 10px;
  background: var(--raised);
  border: 1px solid var(--border);
  box-shadow: var(--shadow-2);
  cursor: pointer;
}

.toast svg {
  flex: none;
  margin-top: 2px;
}

.toast-success svg {
  color: var(--success);
}

.toast-error svg {
  color: var(--danger);
}

.texts {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.text {
  font-size: 13.5px;
  font-weight: 500;
  color: var(--text);
}

.detail {
  font-size: 12px;
  color: var(--text-3);
  word-break: break-all;
}

.dismiss {
  border: none;
  background: transparent;
  color: var(--text-3);
  cursor: pointer;
  padding: 2px;
  border-radius: 5px;
  flex: none;
}

.toast-enter-active,
.toast-leave-active {
  transition: opacity 0.2s ease, transform 0.2s ease;
}

.toast-enter-from,
.toast-leave-to {
  opacity: 0;
  transform: translateY(-8px);
}

@media (max-width: 520px) {
  .toaster {
    top: 12px;
  }
}
</style>
