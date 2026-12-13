<script setup lang="ts">
import { ref } from 'vue'

import { apiDeleteVisitor, apiUpdateVisitor, apiVisitorEnable } from '@/api/client'
import type { VisitorView } from '@/api/types'
import AppIcon from '@/components/AppIcon.vue'
import StatusBadge from '@/components/StatusBadge.vue'
import { copyText } from '@/lib/clipboard'
import { confirmAction, promptText } from '@/lib/dialogs'
import { refreshOverview, store } from '@/lib/store'
import { toastError, toastSuccess } from '@/lib/toast'
import { t } from '@/i18n'
import VisitorDialog from '../dialogs/VisitorDialog.vue'

const createOpen = ref(false)

function entryAddr(v: VisitorView): string {
  return `${v.bind_addr}:${v.local_port}`
}

async function copyEntry(v: VisitorView): Promise<void> {
  const ok = await copyText(entryAddr(v))
  if (ok) toastSuccess(t('toast.addressCopied'))
}

async function edit(v: VisitorView): Promise<void> {
  const name = await promptText({
    title: t('visitor.editTitle'),
    label: t('visitorForm.nameLabel'),
    placeholder: t('visitorForm.namePlaceholder'),
    initialValue: v.name,
    maxLength: 64,
    hint: t('visitor.editHint'),
    validate: (value) => (value ? null : t('visitorForm.namePlaceholder')),
  })
  if (name === null || name === v.name) return
  try {
    await apiUpdateVisitor(v.id, { name })
    toastSuccess(t('toast.visitorSaved'))
    await refreshOverview()
  } catch (e) {
    toastError(e)
  }
}

async function setEnabled(v: VisitorView, enabled: boolean): Promise<void> {
  try {
    await apiVisitorEnable(v.id, enabled)
    toastSuccess(t(enabled ? 'visitor.statusOn' : 'visitor.statusOff'))
    await refreshOverview()
  } catch (e) {
    toastError(e)
  }
}

async function remove(v: VisitorView): Promise<void> {
  const ok = await confirmAction({
    title: t('visitor.deleteTitle'),
    text: t('visitor.deleteText', { name: v.name }),
    confirmLabel: t('visitor.deleteAction'),
    danger: true,
  })
  if (!ok) return
  try {
    await apiDeleteVisitor(v.id)
    toastSuccess(t('toast.visitorDeleted'))
    await refreshOverview()
  } catch (e) {
    toastError(e)
  }
}
</script>

<template>
  <section class="card" aria-labelledby="visitors-title">
    <header class="section-head">
      <div class="head-texts">
        <h2 id="visitors-title" class="section-title">{{ t('workspace.visitorsTitle') }}</h2>
        <p class="section-sub">{{ t('workspace.visitorsSub') }}</p>
      </div>
      <button class="btn btn-sm" type="button" @click="createOpen = true">
        <AppIcon name="plus" :size="14" />
        {{ t('workspace.newVisitor') }}
      </button>
    </header>

    <ul v-if="store.visitors.length" class="rows">
      <li v-for="v in store.visitors" :key="v.id" class="row">
        <div class="glyph" :class="{ online: v.enabled }">
          <AppIcon name="lock" :size="19" />
        </div>

        <div class="main-col">
          <div class="line-1">
            <span class="name">{{ v.name }}</span>
            <StatusBadge
              :tone="v.enabled ? 'success' : 'warning'"
              :icon="v.enabled ? 'check-circle' : 'pause'"
              :label="t(v.enabled ? 'visitor.statusOn' : 'visitor.statusOff')"
            />
          </div>
          <div class="line-2">
            <span class="meta">
              <AppIcon name="device" :size="12" />
              {{ v.device_name || v.device_id }}
            </span>
            <span class="meta">
              {{ t('visitor.targetLabel') }}: {{ v.target_app_name || '—' }}
            </span>
            <span class="addr">
              <code :title="entryAddr(v)">{{ entryAddr(v) }}</code>
              <button
                class="mini-copy"
                type="button"
                :aria-label="t('visitor.copyEntry')"
                :title="t('visitor.copyEntry')"
                @click="copyEntry(v)"
              >
                <AppIcon name="copy" :size="13" />
              </button>
            </span>
          </div>
        </div>

        <div class="actions">
          <button class="icon-btn" type="button" :title="t('common.edit')" :aria-label="t('common.edit')" @click="edit(v)">
            <AppIcon name="edit" :size="15" />
          </button>
          <button
            class="icon-btn"
            type="button"
            :title="v.enabled ? t('app.actionPause') : t('app.actionResume')"
            :aria-label="v.enabled ? t('app.actionPause') : t('app.actionResume')"
            @click="setEnabled(v, !v.enabled)"
          >
            <AppIcon :name="v.enabled ? 'pause' : 'play'" :size="15" />
          </button>
          <button class="icon-btn danger" type="button" :title="t('common.delete')" :aria-label="t('common.delete')" @click="remove(v)">
            <AppIcon name="trash" :size="15" />
          </button>
        </div>
      </li>
    </ul>

    <div v-else class="empty">
      <div class="empty-icon"><AppIcon name="lock" :size="24" /></div>
      <p class="empty-title">{{ t('workspace.emptyVisitorsTitle') }}</p>
      <p class="empty-hint">{{ t('workspace.emptyVisitorsHint') }}</p>
      <button class="btn btn-primary btn-sm" type="button" @click="createOpen = true">
        <AppIcon name="plus" :size="14" />
        {{ t('workspace.newVisitor') }}
      </button>
    </div>

    <VisitorDialog v-model:open="createOpen" />
  </section>
</template>

<style scoped>
.meta {
  display: inline-flex;
  align-items: center;
  gap: 4px;
}
</style>
