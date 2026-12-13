<script setup lang="ts">
/*
 * The single workspace: devices, apps, private access and the mesh-network
 * roadmap card. All creation/editing happens in drawers and modals.
 */
import { onMounted, onUnmounted, ref } from 'vue'

import { refreshServerInfo, startPolling, stopPolling, store } from '@/lib/store'
import { formatRelative } from '@/lib/format'
import { t } from '@/i18n'
import AppIcon from '@/components/AppIcon.vue'
import TopBar from '@/components/TopBar.vue'
import DevicesSection from './sections/DevicesSection.vue'
import AppsSection from './sections/AppsSection.vue'
import VisitorsSection from './sections/VisitorsSection.vue'

onMounted(() => {
  void refreshServerInfo()
  startPolling()
})

onUnmounted(() => stopPolling())

const refreshedAt = ref(0)
const timer = window.setInterval(() => (refreshedAt.value = Date.now()), 1000)
onUnmounted(() => window.clearInterval(timer))
</script>

<template>
  <div class="workspace">
    <TopBar />

    <main class="main">
      <div class="head">
        <h1 class="page-title">FRP.HK</h1>
        <span
          v-if="store.lastRefreshed"
          class="refreshed"
          :title="t('workspace.refreshedAt', { time: '' })"
        >
          <AppIcon name="refresh" :size="12" />
          {{ t('workspace.refreshedAt', { time: formatRelative(Math.floor(store.lastRefreshed / 1000), refreshedAt / 1000) }) }}
        </span>
      </div>

      <DevicesSection />
      <AppsSection />
      <VisitorsSection />

      <!-- roadmap placeholder: clearly labeled as under development -->
      <section class="card roadmap" aria-disabled="true">
        <div class="roadmap-icon"><AppIcon name="network" :size="22" /></div>
        <div class="roadmap-texts">
          <div class="roadmap-head">
            <h2 class="section-title">{{ t('workspace.roadmapTitle') }}</h2>
            <span class="dev-badge">
              <AppIcon name="clock" :size="12" />
              {{ t('workspace.roadmapBadge') }}
            </span>
          </div>
          <p class="roadmap-desc">{{ t('workspace.roadmapDesc') }}</p>
        </div>
      </section>
    </main>
  </div>
</template>

<style scoped>
.main {
  max-width: 980px;
  margin: 0 auto;
  padding: 26px clamp(14px, 3vw, 28px) 64px;
  display: flex;
  flex-direction: column;
  gap: 26px;
}

.head {
  display: flex;
  align-items: baseline;
  gap: 12px;
}

.page-title {
  font-size: 22px;
  font-weight: 700;
  letter-spacing: -0.02em;
}

.refreshed {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  font-size: 12px;
  color: var(--text-3);
}

.card {
  background: var(--surface);
  border: 1px solid var(--border);
  border-radius: var(--radius-m);
  box-shadow: var(--shadow-1);
}

.roadmap {
  display: flex;
  gap: 16px;
  padding: 20px;
  align-items: flex-start;
  opacity: 0.88;
}

.roadmap-icon {
  width: 44px;
  height: 44px;
  border-radius: 12px;
  display: grid;
  place-items: center;
  background: var(--surface-2);
  color: var(--text-3);
  flex: none;
  border: 1px dashed var(--border-strong);
}

.roadmap-texts {
  min-width: 0;
  flex: 1;
}

.roadmap-head {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
}

.section-title {
  font-size: 15.5px;
  font-weight: 600;
  letter-spacing: -0.01em;
}

.dev-badge {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  font-size: 11.5px;
  font-weight: 500;
  color: var(--text-2);
  background: var(--surface-2);
  border: 1px solid var(--border);
  border-radius: 999px;
  padding: 2px 9px;
  white-space: nowrap;
}

.roadmap-desc {
  margin-top: 6px;
  font-size: 13px;
  color: var(--text-3);
  line-height: 1.6;
  max-width: 60ch;
}
</style>
