<script setup lang="ts">
/*
 * Top bar: brand, language switch, theme switch, settings, logout.
 * Single workspace layout — no left navigation.
 */
import { computed, onBeforeUnmount, ref } from 'vue'
import { useRouter } from 'vue-router'

import { getLocale, setLocale, t } from '@/i18n'
import { getThemeMode, setTheme, type ThemeMode } from '@/lib/theme'
import { logout, store } from '@/lib/store'
import AppIcon from './AppIcon.vue'
import SettingsModal from './SettingsModal.vue'

const router = useRouter()

const settingsOpen = ref(false)
const langOpen = ref(false)

const themeMode = computed(getThemeMode)
const locale = computed(getLocale)

const themeOptions: { mode: ThemeMode; icon: 'sun' | 'moon' | 'monitor'; label: () => string }[] = [
  { mode: 'light', icon: 'sun', label: () => t('topbar.themeLight') },
  { mode: 'dark', icon: 'moon', label: () => t('topbar.themeDark') },
  { mode: 'system', icon: 'monitor', label: () => t('topbar.themeSystem') },
]

function pickLocale(next: 'zh-CN' | 'en'): void {
  setLocale(next)
  langOpen.value = false
}

function onDocClick(e: MouseEvent): void {
  if (!(e.target instanceof Element)) return
  if (!e.target.closest('.lang-wrap')) langOpen.value = false
}

document.addEventListener('click', onDocClick)
onBeforeUnmount(() => document.removeEventListener('click', onDocClick))

async function onLogout(): Promise<void> {
  await logout()
  router.replace('/login')
}
</script>

<template>
  <header class="topbar">
    <div class="brand">
      <span class="mark"><AppIcon name="logo" :size="21" /></span>
      <span class="name">FRP.HK</span>
    </div>

    <div class="actions">
      <!-- language -->
      <div class="lang-wrap">
        <button
          class="btn btn-ghost btn-sm lang-btn"
          type="button"
          :aria-label="t('a11y.language')"
          :aria-expanded="langOpen"
          @click.stop="langOpen = !langOpen"
        >
          <AppIcon name="globe" :size="15" />
          <span class="lang-label">{{ locale === 'zh-CN' ? t('topbar.langZh') : t('topbar.langEn') }}</span>
          <AppIcon name="chevron-down" :size="13" />
        </button>
        <Transition name="fade">
          <div v-if="langOpen" class="menu" role="menu">
            <button
              class="menu-item"
              role="menuitem"
              type="button"
              :aria-pressed="locale === 'zh-CN'"
              @click="pickLocale('zh-CN')"
            >
              <span>{{ t('topbar.langZh') }}</span>
              <AppIcon v-if="locale === 'zh-CN'" name="check" :size="14" />
            </button>
            <button
              class="menu-item"
              role="menuitem"
              type="button"
              :aria-pressed="locale === 'en'"
              @click="pickLocale('en')"
            >
              <span>{{ t('topbar.langEn') }}</span>
              <AppIcon v-if="locale === 'en'" name="check" :size="14" />
            </button>
          </div>
        </Transition>
      </div>

      <!-- theme -->
      <div class="seg theme-seg" role="group" :aria-label="t('a11y.theme')">
        <button
          v-for="opt in themeOptions"
          :key="opt.mode"
          type="button"
          :aria-pressed="themeMode === opt.mode"
          :title="opt.label()"
          :aria-label="opt.label()"
          @click="setTheme(opt.mode)"
        >
          <AppIcon :name="opt.icon" :size="15" />
        </button>
      </div>

      <button
        class="btn btn-ghost btn-sm"
        type="button"
        :aria-label="t('a11y.settings')"
        :title="t('a11y.settings')"
        @click="settingsOpen = true"
      >
        <AppIcon name="settings" :size="15" />
        <span class="txt">{{ t('a11y.settings') }}</span>
      </button>

      <span class="divider" aria-hidden="true" />

      <button
        class="btn btn-ghost btn-sm"
        type="button"
        :aria-label="t('a11y.logout')"
        :title="t('a11y.logout')"
        @click="onLogout"
      >
        <AppIcon name="logout" :size="15" />
        <span class="txt">{{ t('a11y.logout') }}</span>
      </button>
    </div>

    <SettingsModal v-model:open="settingsOpen" :version="store.version" />
  </header>
</template>

<style scoped>
.topbar {
  position: sticky;
  top: 0;
  z-index: 50;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  height: 58px;
  padding: 0 clamp(14px, 3vw, 28px);
  background: color-mix(in srgb, var(--surface) 86%, transparent);
  backdrop-filter: blur(10px);
  -webkit-backdrop-filter: blur(10px);
  border-bottom: 1px solid var(--border);
}

.brand {
  display: flex;
  align-items: center;
  gap: 9px;
  min-width: 0;
}

.mark {
  width: 32px;
  height: 32px;
  border-radius: 9px;
  display: grid;
  place-items: center;
  color: var(--primary);
  background: var(--primary-soft);
  flex: none;
}

.name {
  font-size: 15.5px;
  font-weight: 700;
  letter-spacing: -0.01em;
}

.actions {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.txt {
  display: none;
}

.divider {
  width: 1px;
  height: 20px;
  background: var(--border);
  margin: 0 2px;
}

/* language dropdown */
.lang-wrap {
  position: relative;
}

.lang-btn {
  height: 34px;
}

.lang-label {
  max-width: 96px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.menu {
  position: absolute;
  top: calc(100% + 6px);
  right: 0;
  min-width: 150px;
  background: var(--raised);
  border: 1px solid var(--border);
  border-radius: 10px;
  box-shadow: var(--shadow-2);
  padding: 4px;
  display: flex;
  flex-direction: column;
}

.menu-item {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  border: none;
  background: transparent;
  padding: 8px 10px;
  border-radius: 7px;
  font-size: 13px;
  cursor: pointer;
  color: var(--text);
  text-align: left;
}

.menu-item:hover {
  background: var(--surface-2);
}

.menu-item svg {
  color: var(--primary);
}

.theme-seg > button {
  width: 34px;
  padding: 0;
  justify-content: center;
}

@media (min-width: 640px) {
  .txt {
    display: inline;
  }
}

/* narrow screens: icon-only controls so the bar fits 360px viewports */
@media (max-width: 520px) {
  .topbar {
    gap: 8px;
  }

  .actions {
    gap: 4px;
  }

  .lang-label,
  .lang-btn svg:last-child {
    display: none;
  }

  .lang-btn {
    width: 34px;
    padding: 0;
    justify-content: center;
  }

  .theme-seg > button {
    width: 30px;
  }

  .divider {
    display: none;
  }
}
</style>
