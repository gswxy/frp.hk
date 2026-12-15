<script setup lang="ts">
/*
 * Create a private-access entry (visitor): pick the entry device, the
 * invite-only target app (any device) and a local port.
 */
import { computed, ref, watch } from 'vue'

import { apiCreateVisitor } from '@/api/client'
import AppIcon from '@/components/AppIcon.vue'
import BaseModal from '@/components/BaseModal.vue'
import { refreshOverview, store } from '@/lib/store'
import { toastError, toastSuccess } from '@/lib/toast'
import { t } from '@/i18n'

const props = defineProps<{ open: boolean }>()
const emit = defineEmits<{ (e: 'update:open', value: boolean): void }>()

/** Writable computed bound to the parent's v-model:open. */
const open = computed({
  get: () => props.open,
  set: (value: boolean) => emit('update:open', value),
})

const secret = ref('')
const deviceId = ref('')
const targetAppId = ref('')
const name = ref('')
const localPort = ref('')
const bindAddr = ref('')
const submitting = ref(false)
const error = ref('')

watch(open, (isOpen) => {
  secret.value = ''
  if (!isOpen) return
  deviceId.value = ''
  targetAppId.value = ''
  name.value = ''
  localPort.value = ''
  bindAddr.value = ''
  submitting.value = false
  error.value = ''
  // sensible default: first online device
  const firstOnline = store.devices.find((d) => d.online && !d.revoked) ?? store.devices.find((d) => !d.revoked)
  deviceId.value = firstOnline?.id ?? ''
})

const selectableDevices = computed(() => store.devices.filter((d) => !d.revoked))

const stcpApps = computed(() => store.apps.filter((a) => a.kind === 'stcp'))

function portValid(): boolean {
  const n = Number(localPort.value)
  return Number.isInteger(n) && n >= 1 && n <= 65535
}

function canSubmit(): boolean {
  return !!deviceId.value && !!targetAppId.value && secret.value.length >= 16 && portValid() && !submitting.value
}

async function submit(): Promise<void> {
  if (!submitting.value && canSubmit()) {
    error.value = ''
    if (!deviceId.value) {
      error.value = t('visitorForm.validationDevice')
      return
    }
    if (!portValid()) {
      error.value = t('visitorForm.validationPort')
      return
    }
    submitting.value = true
    try {
      await apiCreateVisitor({
        secret: secret.value,
        device_id: deviceId.value,
        name: name.value.trim(),
        target_device_id: stcpApps.value.find((a) => a.id === targetAppId.value)?.device_id ?? '',
        target_app_id: targetAppId.value,
        local_port: Number(localPort.value),
        bind_addr: bindAddr.value.trim(),
      })
      toastSuccess(t('toast.visitorCreated'))
      open.value = false
      await refreshOverview()
    } catch (e) {
      toastError(e)
    } finally {
      submitting.value = false
    }
  }
}
</script>

<template>
  <BaseModal v-model:open="open" :title="t('visitorForm.title')">
    <form class="vf" @submit.prevent="submit">
      <p class="desc">{{ t('visitorForm.subtitle') }}</p>

      <div class="field">
        <label for="vf-device">{{ t('visitorForm.deviceLabel') }}</label>
        <select id="vf-device" v-model="deviceId" class="select" data-autofocus>
          <option value="" disabled>—</option>
          <option v-for="d in selectableDevices" :key="d.id" :value="d.id">
            {{ d.name }}{{ d.online ? '' : ` (${t('device.cardOffline')})` }}
          </option>
        </select>
        <p class="hint">{{ t('visitorForm.deviceHint') }}</p>
      </div>

      <div class="field">
        <label for="vf-target">{{ t('visitorForm.targetLabel') }}</label>
        <select id="vf-target" v-model="targetAppId" class="select" :disabled="!stcpApps.length">
          <option value="" disabled>—</option>
          <option v-for="a in stcpApps" :key="a.id" :value="a.id">
            {{ a.name }} ({{ store.devices.find((d) => d.id === a.device_id)?.name ?? a.device_id }})
          </option>
        </select>
        <p v-if="!stcpApps.length" class="hint hint-danger">
          <AppIcon name="info" :size="12" />
          {{ t('visitorForm.noStcpApps') }}
        </p>
        <p v-else class="hint">{{ t('visitorForm.targetHint') }}</p>
      </div>

      <div class="field">
        <label for="vf-secret">{{ t('visitorForm.secretLabel') }}</label>
        <input id="vf-secret" v-model="secret" type="password" class="input" autocomplete="off" maxlength="256" required />
      </div>

      <div class="grid-2">
        <div class="field">
          <label for="vf-name">{{ t('visitorForm.nameLabel') }}</label>
          <input id="vf-name" v-model="name" class="input" type="text" :placeholder="t('visitorForm.namePlaceholder')" maxlength="64" />
        </div>
        <div class="field">
          <label for="vf-port">{{ t('visitorForm.portLabel') }}</label>
          <input
            id="vf-port"
            v-model="localPort"
            class="input mono"
            type="text"
            inputmode="numeric"
            placeholder="8080"
            :aria-invalid="localPort && !portValid() ? 'true' : undefined"
          />
        </div>
      </div>

      <details class="advanced">
        <summary>{{ t('common.advanced') }}</summary>
        <div class="adv-body">
          <div class="field">
            <label for="vf-bind">{{ t('visitorForm.bindAddrLabel') }}</label>
            <input id="vf-bind" v-model="bindAddr" class="input mono" type="text" placeholder="127.0.0.1" spellcheck="false" />
            <p class="hint">{{ t('visitorForm.bindAddrHint') }}</p>
          </div>
        </div>
      </details>

      <p v-if="error" class="hint hint-danger" role="alert">{{ error }}</p>
      <p v-if="localPort && !portValid()" class="hint hint-danger" role="alert">{{ t('visitorForm.validationPort') }}</p>

      <div class="actions">
        <button class="btn" type="button" @click="open = false">{{ t('common.cancel') }}</button>
        <button class="btn btn-primary" type="submit" :disabled="!canSubmit()">
          <span v-if="submitting" class="spinner" aria-hidden="true" />
          {{ submitting ? t('common.submitting') : t('visitorForm.createBtn') }}
        </button>
      </div>
    </form>
  </BaseModal>
</template>

<style scoped>
.vf {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.desc {
  font-size: 13px;
  color: var(--text-2);
  line-height: 1.6;
  margin-top: -4px;
}

.field {
  display: flex;
  flex-direction: column;
  gap: 6px;
  min-width: 0;
}

.field > label {
  font-size: 13px;
  font-weight: 500;
  color: var(--text-2);
}

.grid-2 {
  display: grid;
  grid-template-columns: 1.4fr 1fr;
  gap: 12px;
}

.advanced {
  border: 1px solid var(--border);
  border-radius: var(--radius-s);
  background: var(--surface-2);
}

.advanced summary {
  cursor: pointer;
  padding: 10px 12px;
  font-size: 13px;
  font-weight: 500;
  color: var(--text-2);
  user-select: none;
  list-style: none;
  display: flex;
  align-items: center;
  gap: 6px;
}

.advanced summary::-webkit-details-marker {
  display: none;
}

.advanced summary::before {
  content: '';
  width: 7px;
  height: 7px;
  border-right: 1.6px solid currentColor;
  border-bottom: 1.6px solid currentColor;
  transform: rotate(-45deg);
  transition: transform 0.15s ease;
}

.advanced[open] summary::before {
  transform: rotate(45deg);
}

.adv-body {
  padding: 12px;
  border-top: 1px solid var(--border);
}

.actions {
  display: flex;
  justify-content: flex-end;
  gap: 10px;
}

@media (max-width: 420px) {
  .grid-2 {
    grid-template-columns: 1fr;
  }
}
</style>
