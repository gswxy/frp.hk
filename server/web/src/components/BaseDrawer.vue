<script setup lang="ts">
/*
 * Right-side slide-out drawer for creation/editing flows.
 */
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'

import { t } from '@/i18n'
import AppIcon from './AppIcon.vue'

const props = withDefaults(
  defineProps<{
    open: boolean
    title?: string
    persistent?: boolean
  }>(),
  { title: '', persistent: false }
)

const emit = defineEmits<{ (e: 'update:open', value: boolean): void }>()

const panel = ref<HTMLElement | null>(null)

const style = computed(() => ({ zIndex: '90' }))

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
      requestAnimationFrame(() => panel.value?.focus({ preventScroll: true }))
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
        <Transition name="slide" appear>
          <section
            v-if="open"
            ref="panel"
            class="drawer"
            role="dialog"
            aria-modal="true"
            :aria-label="title || undefined"
            tabindex="-1"
          >
            <header class="head">
              <h2 class="title">{{ title }}</h2>
              <button class="close" type="button" :aria-label="t('a11y.closeDialog')" @click="close">
                <AppIcon name="close" :size="17" />
              </button>
            </header>
            <div class="body">
              <slot />
            </div>
          </section>
        </Transition>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.overlay {
  position: fixed;
  inset: 0;
  background: var(--overlay);
}

.drawer {
  position: absolute;
  top: 0;
  right: 0;
  bottom: 0;
  width: min(500px, 100vw);
  background: var(--raised);
  border-left: 1px solid var(--border);
  box-shadow: var(--shadow-3);
  display: flex;
  flex-direction: column;
  outline: none;
}

.head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 16px 20px;
  border-bottom: 1px solid var(--border);
  flex: none;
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
}

.close:hover {
  background: var(--surface-2);
  color: var(--text);
}

.body {
  flex: 1;
  overflow-y: auto;
  padding: 20px;
  overscroll-behavior: contain;
}

/* transitions */
.slide-enter-active {
  transition: transform 0.26s cubic-bezier(0.32, 0.72, 0.25, 1);
}

.slide-leave-active {
  transition: transform 0.2s ease-in;
}

.slide-enter-from,
.slide-leave-to {
  transform: translateX(100%);
}

@media (max-width: 520px) {
  .drawer {
    width: 100vw;
    border-left: none;
  }
}
</style>
