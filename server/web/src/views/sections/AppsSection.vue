<script setup lang="ts">
import { computed, ref } from 'vue'

import { apiAppEnable, apiDeleteApp } from '@/api/client'
import type { AppView } from '@/api/types'
import AppIcon, { type IconName } from '@/components/AppIcon.vue'
import StatusBadge from '@/components/StatusBadge.vue'
import { confirmAction } from '@/lib/dialogs'
import { copyText } from '@/lib/clipboard'
import { appStatus, type StatusIcon } from '@/lib/appStatus'
import { formatBytes, formatNumber, formatRelative } from '@/lib/format'
import { deviceById, refreshOverview, store, useLiveStats } from '@/lib/store'
import { toastError, toastSuccess } from '@/lib/toast'
import { t } from '@/i18n'
import AppDrawer from '../dialogs/AppDrawer.vue'

const live = useLiveStats()

const drawerOpen = ref(false)
const editingApp = ref<AppView | null>(null)
const expanded = ref<Set<string>>(new Set())

function openCreate(): void {
  editingApp.value = null
  drawerOpen.value = true
}

function openEdit(app: AppView): void {
  editingApp.value = app
  drawerOpen.value = true
}

function toggleExpand(id: string): void {
  const next = new Set(expanded.value)
  if (next.has(id)) next.delete(id)
  else next.add(id)
  expanded.value = next
}

function kindIcon(kind: AppView['kind']): IconName {
  switch (kind) {
    case 'http':
      return 'globe'
    case 'stcp':
      return 'lock'
    case 'tls':
      return 'shield'
    default:
      return 'terminal'
  }
}

function kindBadge(kind: AppView['kind']): { label: string; tone: 'info' | 'primary' | 'neutral'; icon: IconName } {
  switch (kind) {
    case 'http':
      return { label: t('app.badgeWeb'), tone: 'primary', icon: 'globe' }
    case 'stcp':
      return { label: t('app.badgeInvite'), tone: 'neutral', icon: 'lock' }
    default:
      return { label: t('app.badgePublic'), tone: 'info', icon: 'globeApp' }
  }
}

/** tcp/udp/tls get host:port, http gets a URL, stcp has no public address. */
function accessText(app: AppView): string {
  if (app.kind === 'stcp') return ''
  if (app.kind === 'http') return app.access.url || app.access.host
  return app.access.port ? `${app.access.host}:${app.access.port}` : app.access.host
}

function copyAddress(app: AppView): void {
  const text = accessText(app)
  if (!text) return
  void copyText(text).then((ok) => {
    if (ok) toastSuccess(t('toast.addressCopied'))
  })
}

interface RowModel {
  app: AppView
  deviceName: string
  status: ReturnType<typeof appStatus>
  conns: string
  bytesIn: string
  bytesOut: string
  address: string
}

const rows = computed<RowModel[]>(() =>
  store.apps.map((app) => {
    const st = live[app.id] ?? app.status
    const merged: AppView = { ...app, status: st }
    return {
      app: merged,
      deviceName: deviceById(app.device_id)?.name ?? app.device_id,
      status: appStatus(merged, deviceById(app.device_id)),
      conns: t('app.conns', { active: formatNumber(st.conns_active), total: formatNumber(st.conns_total) }),
      bytesIn: formatBytes(st.bytes_in),
      bytesOut: formatBytes(st.bytes_out),
      address: accessText(app),
    }
  })
)

async function setEnabled(app: AppView, enabled: boolean): Promise<void> {
  try {
    await apiAppEnable(app.id, enabled)
    toastSuccess(t(enabled ? 'app.resumeToast' : 'app.pauseToast', { name: app.name }))
    await refreshOverview()
  } catch (e) {
    toastError(e)
  }
}

async function remove(app: AppView): Promise<void> {
  const ok = await confirmAction({
    title: t('app.deleteTitle'),
    text: t('app.deleteText', { name: app.name }),
    confirmLabel: t('app.deleteAction'),
    danger: true,
  })
  if (!ok) return
  try {
    await apiDeleteApp(app.id)
    toastSuccess(t('toast.appDeleted'))
    await refreshOverview()
  } catch (e) {
    toastError(e)
  }
}
</script>

<template>
  <section class="card" aria-labelledby="apps-title">
    <header class="section-head">
      <div class="head-texts">
        <h2 id="apps-title" class="section-title">{{ t('workspace.appsTitle') }}</h2>
        <p class="section-sub">{{ t('workspace.appsSub') }}</p>
      </div>
      <button class="btn btn-primary btn-sm" type="button" @click="openCreate">
        <AppIcon name="plus" :size="14" />
        {{ t('workspace.newApp') }}
      </button>
    </header>

    <ul v-if="rows.length" class="rows">
      <li v-for="row in rows" :key="row.app.id" class="app-row">
        <div class="row">
          <div class="glyph" :class="{ online: row.status.kind === 'running' }">
            <AppIcon :name="kindIcon(row.app.kind)" :size="19" />
          </div>

          <div class="main-col">
            <div class="line-1">
              <span class="name">{{ row.app.name }}</span>
              <StatusBadge :tone="kindBadge(row.app.kind).tone" :icon="kindBadge(row.app.kind).icon" :label="kindBadge(row.app.kind).label" />
            </div>
            <div class="line-2">
              <span class="meta">{{ t('app.deviceOf', { name: row.deviceName }) }}</span>
              <span v-if="row.address" class="addr">
                <code :title="row.address">{{ row.address }}</code>
                <button
                  class="mini-copy"
                  type="button"
                  :aria-label="t('common.copy')"
                  :title="t('common.copy')"
                  @click="copyAddress(row.app)"
                >
                  <AppIcon name="copy" :size="13" />
                </button>
              </span>
              <span v-else-if="row.app.kind === 'stcp'" class="meta stcp-hint">
                <AppIcon name="lock" :size="12" />
                {{ t('app.stcpNoAddress') }}
              </span>
            </div>
          </div>

          <div class="side">
            <div class="stats" :title="`${t('app.download')} ${row.bytesIn} · ${t('app.upload')} ${row.bytesOut}`">
              <span class="stat">
                <AppIcon name="chevron-right" :size="11" class="swap" />
                {{ row.conns }}
              </span>
              <span class="stat">
                <AppIcon name="arrow-down" :size="11" />
                {{ row.bytesIn }}
              </span>
              <span class="stat">
                <AppIcon name="arrow-up" :size="11" />
                {{ row.bytesOut }}
              </span>
            </div>

            <StatusBadge
              :tone="row.status.tone"
              :icon="row.status.icon as StatusIcon"
              :label="t(row.status.labelKey)"
              :title="t(row.status.descKey)"
            />

            <div class="actions">
              <button
                class="icon-btn"
                type="button"
                :title="row.app.enabled ? t('app.actionPause') : t('app.actionResume')"
                :aria-label="row.app.enabled ? t('app.actionPause') : t('app.actionResume')"
                @click="setEnabled(row.app, !row.app.enabled)"
              >
                <AppIcon :name="row.app.enabled ? 'pause' : 'play'" :size="15" />
              </button>
              <button class="icon-btn" type="button" :title="t('common.edit')" :aria-label="t('common.edit')" @click="openEdit(row.app)">
                <AppIcon name="edit" :size="15" />
              </button>
              <button class="icon-btn danger" type="button" :title="t('common.delete')" :aria-label="t('common.delete')" @click="remove(row.app)">
                <AppIcon name="trash" :size="15" />
              </button>
              <button
                class="icon-btn"
                type="button"
                :title="t(row.status.descKey)"
                :aria-expanded="expanded.has(row.app.id)"
                @click="toggleExpand(row.app.id)"
              >
                <AppIcon name="chevron-down" :size="15" :class="{ flip: expanded.has(row.app.id) }" />
              </button>
            </div>
          </div>
        </div>

        <div v-if="expanded.has(row.app.id)" class="detail">
          <div class="detail-grid">
            <div class="detail-item">
              <span class="detail-label">{{ t('app.localAddrLabel') }}</span>
              <code class="detail-mono">{{ row.app.local_addr }}</code>
            </div>
            <div class="detail-item">
              <span class="detail-label">{{ t('wizard.protocolLabel') }}</span>
              <code class="detail-mono">{{ row.app.kind.toUpperCase() }}</code>
            </div>
            <div class="detail-item">
              <span class="detail-label">{{ t('device.createdAt', { time: formatRelative(row.app.created_at) }) }}</span>
              <span class="detail-mono">{{ t('app.addressLabel') }}: {{ row.address || t('app.stcpNoAddress') }}</span>
            </div>
          </div>
          <p class="detail-desc">
            <AppIcon :name="row.status.icon as StatusIcon" :size="13" />
            {{ t(row.status.descKey) }}
          </p>
          <p v-if="row.app.status.last_error" class="detail-error">
            <span class="detail-label">{{ t('app.lastErrorLabel') }}</span>
            <code>{{ row.app.status.last_error }}</code>
          </p>
        </div>
      </li>
    </ul>

    <div v-else class="empty">
      <div class="empty-icon"><AppIcon name="grid" :size="24" /></div>
      <p class="empty-title">{{ t('workspace.emptyAppsTitle') }}</p>
      <p class="empty-hint">{{ t('workspace.emptyAppsHint') }}</p>
      <button class="btn btn-primary btn-sm" type="button" @click="openCreate">
        <AppIcon name="plus" :size="14" />
        {{ t('workspace.newApp') }}
      </button>
    </div>

    <AppDrawer v-model:open="drawerOpen" :app="editingApp" />
  </section>
</template>

<style>
.app-row {
  border-bottom: 1px solid var(--border);
}

.app-row:last-child {
  border-bottom: none;
}

.app-row .detail {
  padding: 0 20px 14px 74px;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.detail-grid {
  display: flex;
  gap: 24px;
  flex-wrap: wrap;
}

.detail-item {
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.detail-label {
  font-size: 11px;
  color: var(--text-3);
  text-transform: uppercase;
  letter-spacing: 0.04em;
}

.detail-mono {
  font-family: var(--font-mono);
  font-size: 12.5px;
  color: var(--text-2);
}

.detail-desc {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 12.5px;
  color: var(--text-2);
}

.detail-error {
  display: flex;
  flex-direction: column;
  gap: 4px;
  background: var(--danger-soft);
  border-radius: 8px;
  padding: 8px 10px;
}

.detail-error code {
  font-family: var(--font-mono);
  font-size: 12px;
  color: var(--danger);
  word-break: break-all;
}

.side {
  display: flex;
  align-items: center;
  gap: 14px;
  flex: none;
}

.stats {
  display: flex;
  align-items: center;
  gap: 10px;
}

.stat {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  font-size: 12px;
  color: var(--text-3);
  white-space: nowrap;
  font-variant-numeric: tabular-nums;
}

.stat svg {
  opacity: 0.7;
}

.stat .swap {
  transform: rotate(180deg) scaleX(-1);
}

.stcp-hint {
  display: inline-flex;
  align-items: center;
  gap: 4px;
}

@media (max-width: 760px) {
  .stats {
    display: none;
  }

  .app-row .detail {
    padding-left: 20px;
  }

  .side {
    width: 100%;
    justify-content: space-between;
  }
}

@media (hover: hover) {
  .app-row .row .actions {
    opacity: 0;
    transition: opacity 0.15s ease;
  }

  .app-row .row:hover .actions,
  .app-row .row:focus-within .actions {
    opacity: 1;
  }
}
</style>
