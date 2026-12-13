<script setup lang="ts">
/*
 * Centered modal dialog with overlay. Esc and overlay click close it
 * (unless `persistent`). Teleported to <body>.
 */
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'

import { t } from '@/i18n'
import AppIcon from './AppIcon.vue'

const props = withDefaults(
  defineProps<{
    open: boolean
    title?: string
    persistent?: boolean
    /** z-index tier so stacked dialogs layer correctly */
    tier?: number
  }>(),
  { title: '', persistent: false, tier: 100 }
)

const emit = defineEmits<{ (e: 'update:open', value: boolean): void }>()

const panel = ref<HTMLElement | null>(null)

const style = computed(() => ({ zIndex: String(props.tier) }))

function close(): void {
  if (props.persistent) return
  emit('update:open', false)
}

function onKeydown(e: KeyboardEvent): void {
  if (e.key === 'Escape') close()
}

let locks = 0

watch(
  () => props.open,
  (open) => {
    if (open) {
      window.addEventListener('keydown', onKeydown)
      locks += 1
      if (locks === 1) document.body.style.overflow = 'hidden'
      requestAnimationFrame(() => {
        const target = panel.value?.querySelector<HTMLElement>('[data-autofocus]') ?? panel.value
        target?.focus({ preventScroll: true })
      })
    } else {
      window.removeEventListener('keydown', onKeydown)
      locks = Math.max(0, locks - 1)
      if (locks === 0) document.body.style.overflow = ''
    }
  }
)

onMounted(() => {
  if (props.open) {
    window.addEventListener('keydown', onKeydown)
    locks += 1
    if (locks === 1) document.body.style.overflow = 'hidden'
  }
})

onBeforeUnmount(() => {
  window.removeEventListener('keydown', onKeydown)
  if (props.open) {
    locks = Math.max(0, locks - 1)
    if (locks === 0) document.body.style.overflow = ''
  }
})
</script>

<template>
  <Teleport to="body">
    <Transition name="fade">
      <div v-if="open" class="overlay" :style="style" @mousedown.self="close">
        <div
          ref="panel"
          class="panel"
          role="dialog"
          aria-modal="true"
          :aria-label="title || undefined"
          tabindex="-1"
        >
          <header v-if="title" class="head">
            <h2 class="title">{{ title }}</h2>
            <button class="close" type="button" :aria-label="t('a11y.closeDialog')" @click="close">
              <AppIcon name="close" :size="17" />
            </button>
          </header>
          <div class="body">
            <slot />
          </div>
          <footer v-if="$slots.footer" class="foot">
            <slot name="footer" />
          </footer>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.overlay {
  position: fixed;
  inset: 0;
  background: var(--overlay);
  display: grid;
  place-items: center;
  padding: 20px;
}

.panel {
  background: var(--raised);
  border: 1px solid var(--border);
  border-radius: var(--radius-m);
  box-shadow: var(--shadow-3);
  width: min(460px, 100%);
  max-height: min(86vh, 760px);
  display: flex;
  flex-direction: column;
  outline: none;
}

.panel.wide {
  width: min(560px, 100%);
}

.head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 18px 20px 0;
}

.title {
  font-size: 16px;
  font-weight: 600;
  letter-spacing: -0.01em;
}

.close {
  border: none;
  background: transparent;
  color: var(--text-3);
  width: 34px;
  height: 34px;
  border-radius: 8px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  flex: none;
}

.close:hover {
  background: var(--surface-2);
  color: var(--text);
}

.body {
  padding: 16px 20px;
  overflow-y: auto;
}

.foot {
  display: flex;
  justify-content: flex-end;
  gap: 10px;
  padding: 14px 20px 18px;
  border-top: 1px solid var(--border);
}

@media (max-width: 520px) {
  .overlay {
    padding: 0;
    align-items: end;
  }

  .panel {
    width: 100%;
    max-height: 92vh;
    border-radius: var(--radius-m) var(--radius-m) 0 0;
  }
}
</style>
