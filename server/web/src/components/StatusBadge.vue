<script setup lang="ts">
/*
 * Status badge: icon + text, never color alone.
 */
import AppIcon, { type IconName } from './AppIcon.vue'

withDefaults(
  defineProps<{
    tone?: 'success' | 'warning' | 'danger' | 'neutral' | 'info' | 'primary'
    icon?: IconName
    label: string
    dot?: boolean
    title?: string
  }>(),
  { tone: 'neutral', icon: undefined, dot: false, title: undefined }
)
</script>

<template>
  <span class="badge" :class="`tone-${tone}`" :title="title">
    <AppIcon v-if="icon" :name="icon" :size="13" />
    <span v-else-if="dot" class="dot" aria-hidden="true" />
    <span class="label">{{ label }}</span>
  </span>
</template>

<style scoped>
.badge {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 24px;
  padding: 0 9px;
  border-radius: 999px;
  font-size: 12px;
  font-weight: 500;
  white-space: nowrap;
  max-width: 100%;
}

.badge svg {
  flex: none;
}

.dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  flex: none;
}

.label {
  overflow: hidden;
  text-overflow: ellipsis;
}

.tone-success {
  color: var(--success);
  background: var(--success-soft);
}

.tone-warning {
  color: var(--warning);
  background: var(--warning-soft);
}

.tone-danger {
  color: var(--danger);
  background: var(--danger-soft);
}

.tone-neutral {
  color: var(--text-2);
  background: var(--surface-2);
  border: 1px solid var(--border);
}

.tone-info {
  color: var(--primary);
  background: var(--primary-soft);
}

.tone-primary {
  color: var(--primary);
  background: var(--primary-soft);
}

.tone-success .dot {
  background: var(--success);
}

.tone-warning .dot {
  background: var(--warning);
}

.tone-danger .dot {
  background: var(--danger);
}

.tone-neutral .dot {
  background: var(--text-3);
}

.tone-info .dot,
.tone-primary .dot {
  background: var(--primary);
}
</style>
