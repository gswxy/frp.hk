<script setup lang="ts">
import { ref } from 'vue'

import { apiDeleteDevice, apiRenameDevice, apiRevokeDevice } from '@/api/client'
import type { DeviceView } from '@/api/types'
import AppIcon from '@/components/AppIcon.vue'
import StatusBadge from '@/components/StatusBadge.vue'
import AddDeviceDialog from '../dialogs/AddDeviceDialog.vue'
import { confirmAction, promptText } from '@/lib/dialogs'
import { formatMs, formatRelative } from '@/lib/format'
import { deviceStatus, deviceStatusMeta } from '@/lib/appStatus'
import { refreshOverview, store } from '@/lib/store'
import { toastError, toastSuccess } from '@/lib/toast'
import { t } from '@/i18n'

const addOpen = ref(false)

async function rename(d: DeviceView): Promise<void> {
  const name = await promptText({
    title: t('device.renameTitle'),
    label: t('device.nameLabel'),
    placeholder: t('device.namePlaceholder'),
    initialValue: d.name,
    maxLength: 64,
    validate: (v) => (v ? null : t('device.namePlaceholder')),
  })
  if (name === null || name === d.name) return
  try {
    await apiRenameDevice(d.id, name)
    toastSuccess(t('toast.deviceRenamed'))
    await refreshOverview()
  } catch (e) {
    toastError(e)
  }
}

async function revoke(d: DeviceView): Promise<void> {
  const ok = await confirmAction({
    title: t('device.revokeTitle'),
    text: t('device.revokeText', { name: d.name }),
    confirmLabel: t('device.revokeAction'),
    danger: true,
  })
  if (!ok) return
  try {
    await apiRevokeDevice(d.id)
    toastSuccess(t('toast.deviceRevoked'))
    await refreshOverview()
  } catch (e) {
    toastError(e)
  }
}

async function remove(d: DeviceView): Promise<void> {
  const ok = await confirmAction({
    title: t('device.deleteTitle'),
    text: t('device.deleteText', { name: d.name }),
    confirmLabel: t('device.deleteAction'),
    danger: true,
  })
  if (!ok) return
  try {
    await apiDeleteDevice(d.id)
    toastSuccess(t('toast.deviceDeleted'))
    await refreshOverview()
  } catch (e) {
    toastError(e)
  }
}
</script>

<template>
  <section class="card" aria-labelledby="devices-title">
    <header class="section-head">
      <div class="head-texts">
        <h2 id="devices-title" class="section-title">{{ t('workspace.devicesTitle') }}</h2>
        <p class="section-sub">{{ t('workspace.devicesSub') }}</p>
      </div>
      <button class="btn btn-sm" type="button" @click="addOpen = true">
        <AppIcon name="plus" :size="14" />
        {{ t('workspace.addDevice') }}
      </button>
    </header>

    <ul v-if="store.devices.length" class="rows">
      <li v-for="d in store.devices" :key="d.id" class="row">
        <div class="glyph" :class="{ online: d.online && !d.revoked }">
          <AppIcon name="device" :size="19" />
        </div>

        <div class="main-col">
          <div class="line-1">
            <span class="name">{{ d.name }}</span>
            <StatusBadge
              :tone="deviceStatusMeta[deviceStatus(d)].tone"
              :icon="deviceStatusMeta[deviceStatus(d)].icon"
              :label="t(deviceStatusMeta[deviceStatus(d)].labelKey)"
            />
            <span v-if="d.online && !d.revoked && d.applied_version < d.config_version" class="sr-only">
              {{ t('device.syncingDetail') }}
            </span>
          </div>
          <div class="line-2">
            <span class="meta">{{ d.platform }} · {{ d.arch }}</span>
            <span v-if="d.version" class="meta">v{{ d.version }}</span>
            <span v-if="d.online && !d.revoked" class="meta">
              {{ t('device.latency', { ms: formatMs(d.rtt_ms) }) }}
            </span>
            <span class="meta">{{ t('device.lastSeen', { time: formatRelative(d.last_seen) }) }}</span>
          </div>
        </div>

        <div class="actions">
          <button class="icon-btn" type="button" :title="t('device.actionRename')" :aria-label="t('device.actionRename')" @click="rename(d)">
            <AppIcon name="edit" :size="15" />
          </button>
          <button
            v-if="!d.revoked"
            class="icon-btn"
            type="button"
            :title="t('device.actionRevoke')"
            :aria-label="t('device.actionRevoke')"
            @click="revoke(d)"
          >
            <AppIcon name="lock" :size="15" />
          </button>
          <button class="icon-btn danger" type="button" :title="t('device.actionDelete')" :aria-label="t('device.actionDelete')" @click="remove(d)">
            <AppIcon name="trash" :size="15" />
          </button>
        </div>
      </li>
    </ul>

    <div v-else class="empty">
      <div class="empty-icon"><AppIcon name="device" :size="24" /></div>
      <p class="empty-title">{{ t('workspace.emptyDevicesTitle') }}</p>
      <p class="empty-hint">{{ t('workspace.emptyDevicesHint') }}</p>
      <button class="btn btn-primary btn-sm" type="button" @click="addOpen = true">
        <AppIcon name="plus" :size="14" />
        {{ t('workspace.addDevice') }}
      </button>
    </div>

    <AddDeviceDialog v-model:open="addOpen" />
  </section>
</template>

<style src="../section.css"></style>
