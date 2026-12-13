<script setup lang="ts">
/*
 * Settings modal: public addresses, admin password, server info, backup.
 */
import { computed, ref, watch } from 'vue'

import { apiChangePassword, apiSaveSettings } from '@/api/client'
import AppIcon from '@/components/AppIcon.vue'
import BaseModal from '@/components/BaseModal.vue'
import CodeCopy from '@/components/CodeCopy.vue'
import { refreshOverview, refreshServerInfo, store } from '@/lib/store'
import { toastError, toastSuccess } from '@/lib/toast'
import { t } from '@/i18n'

const props = defineProps<{ version: string; open: boolean }>()
const emit = defineEmits<{ (e: 'update:open', value: boolean): void }>()

/** Writable computed bound to the parent's v-model:open. */
const open = computed({
  get: () => props.open,
  set: (value: boolean) => emit('update:open', value),
})

// addresses
const publicHost = ref('')
const subdomainHost = ref('')
const vhostHttp = ref('')
const vhostHttps = ref('')
const savingAddresses = ref(false)

// password
const currentPassword = ref('')
const newPassword = ref('')
const changingPassword = ref(false)

watch(open, async (isOpen) => {
  if (!isOpen) return
  currentPassword.value = ''
  newPassword.value = ''
  if (!store.serverInfo) await refreshServerInfo()
  const si = store.serverInfo
  if (si) {
    publicHost.value = si.public_host ?? ''
    subdomainHost.value = si.subdomain_host ?? ''
    vhostHttp.value = si.vhost_http ?? ''
    vhostHttps.value = si.vhost_https ?? ''
  }
})

const info = computed(() => store.serverInfo)

function passwordValid(): boolean {
  return newPassword.value.length >= 10
}

async function saveAddresses(): Promise<void> {
  if (savingAddresses.value) return
  savingAddresses.value = true
  try {
    await apiSaveSettings({
      public_host: publicHost.value.trim(),
      subdomain_host: subdomainHost.value.trim(),
      vhost_http_bind: vhostHttp.value.trim(),
      vhost_https_bind: vhostHttps.value.trim(),
    })
    toastSuccess(t('settings.savedAddresses'))
    await refreshServerInfo()
    await refreshOverview()
  } catch (e) {
    toastError(e)
  } finally {
    savingAddresses.value = false
  }
}

async function changePassword(): Promise<void> {
  if (changingPassword.value || !passwordValid()) return
  changingPassword.value = true
  try {
    await apiChangePassword(currentPassword.value, newPassword.value)
    toastSuccess(t('settings.passwordChanged'))
    currentPassword.value = ''
    newPassword.value = ''
  } catch (e) {
    toastError(e)
  } finally {
    changingPassword.value = false
  }
}
</script>

<template>
  <BaseModal v-model:open="open" :title="t('settings.title')" :persistent="false">
    <div class="settings">
      <!-- addresses -->
      <section class="block">
        <h3 class="block-title">{{ t('settings.sectionAddresses') }}</h3>
        <p class="block-hint">{{ t('settings.addressesHint') }}</p>

        <div class="field">
          <label for="set-public">{{ t('settings.publicHost') }}</label>
          <input id="set-public" v-model="publicHost" class="input mono" type="text" placeholder="frp.example.com" spellcheck="false" />
          <p class="hint">{{ t('settings.publicHostHint') }}</p>
        </div>
        <div class="field">
          <label for="set-sub">{{ t('settings.subdomainHost') }}</label>
          <input id="set-sub" v-model="subdomainHost" class="input mono" type="text" placeholder="example.com" spellcheck="false" />
          <p class="hint">{{ t('settings.subdomainHostHint') }}</p>
        </div>
        <div class="grid-2">
          <div class="field">
            <label for="set-vhttp">{{ t('settings.vhostHttp') }}</label>
            <input id="set-vhttp" v-model="vhostHttp" class="input mono" type="text" placeholder=":8080" spellcheck="false" />
          </div>
          <div class="field">
            <label for="set-vhttps">{{ t('settings.vhostHttps') }}</label>
            <input id="set-vhttps" v-model="vhostHttps" class="input mono" type="text" placeholder=":8443" spellcheck="false" />
          </div>
        </div>
        <p class="warn-note">
          <AppIcon name="warning" :size="13" />
          {{ t('settings.bindWarn') }}
        </p>
        <div class="row-end">
          <button class="btn btn-primary btn-sm" type="button" :disabled="savingAddresses" @click="saveAddresses">
            <span v-if="savingAddresses" class="spinner" aria-hidden="true" />
            {{ savingAddresses ? t('common.submitting') : t('common.save') }}
          </button>
        </div>
      </section>

      <!-- security -->
      <section class="block">
        <h3 class="block-title">{{ t('settings.sectionSecurity') }}</h3>
        <form class="pass-form" @submit.prevent="changePassword">
          <p class="block-sub">{{ t('settings.passwordTitle') }}</p>
          <div class="grid-2">
            <div class="field">
              <label for="set-cur">{{ t('settings.currentPassword') }}</label>
              <input id="set-cur" v-model="currentPassword" class="input" type="password" autocomplete="current-password" required />
            </div>
            <div class="field">
              <label for="set-new">{{ t('settings.newPassword') }}</label>
              <input
                id="set-new"
                v-model="newPassword"
                class="input"
                type="password"
                autocomplete="new-password"
                :placeholder="t('settings.newPasswordHint')"
                :aria-invalid="newPassword && !passwordValid() ? 'true' : undefined"
                required
              />
            </div>
          </div>
          <div class="row-end">
            <button class="btn btn-sm" type="submit" :disabled="changingPassword || !currentPassword || !passwordValid()">
              {{ changingPassword ? t('common.submitting') : t('settings.changePassword') }}
            </button>
          </div>
        </form>
      </section>

      <!-- server info -->
      <section class="block">
        <h3 class="block-title">{{ t('settings.sectionServer') }}</h3>
        <dl v-if="info" class="info">
          <div class="info-row">
            <dt>{{ t('settings.infoVersion') }}</dt>
            <dd>{{ props.version || info.version }}</dd>
          </div>
          <div class="info-row">
            <dt>{{ t('settings.infoFingerprint') }}</dt>
            <dd><CodeCopy :text="info.fingerprint" test-id="server-fingerprint" /></dd>
          </div>
          <div class="info-row">
            <dt>{{ t('settings.infoControl') }}</dt>
            <dd class="mono">{{ info.control_bind || t('settings.localOnly') }}</dd>
          </div>
          <div class="info-row">
            <dt>{{ t('settings.infoWeb') }}</dt>
            <dd class="mono">{{ info.web_bind || '—' }}</dd>
          </div>
          <div class="info-row">
            <dt>{{ t('settings.infoVhostHttp') }}</dt>
            <dd class="mono">{{ info.vhost_http || t('settings.localOnly') }}</dd>
          </div>
          <div class="info-row">
            <dt>{{ t('settings.infoVhostHttps') }}</dt>
            <dd class="mono">{{ info.vhost_https || t('settings.localOnly') }}</dd>
          </div>
          <div class="info-row">
            <dt>{{ t('settings.infoSubdomain') }}</dt>
            <dd class="mono">{{ info.subdomain_host || t('settings.localOnly') }}</dd>
          </div>
          <div class="info-row">
            <dt>{{ t('settings.infoDataDir') }}</dt>
            <dd class="mono">{{ info.data_dir }}</dd>
          </div>
        </dl>
        <p v-else class="hint">{{ t('common.loading') }}</p>
      </section>

      <!-- backup -->
      <section class="block">
        <h3 class="block-title">{{ t('settings.backupTitle') }}</h3>
        <p class="block-hint">{{ t('settings.backupHint') }}</p>
        <a class="btn btn-sm" href="/api/backup" download="frphk-backup.json">
          <AppIcon name="download" :size="14" />
          {{ t('settings.backupDownload') }}
        </a>
      </section>
    </div>
  </BaseModal>
</template>

<style scoped>
.settings {
  display: flex;
  flex-direction: column;
  gap: 22px;
}

.block {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.block + .block {
  border-top: 1px solid var(--border);
  padding-top: 18px;
}

.block-title {
  font-size: 13px;
  font-weight: 600;
  color: var(--text);
  text-transform: uppercase;
  letter-spacing: 0.05em;
}

.block-sub {
  font-size: 13px;
  font-weight: 500;
  color: var(--text-2);
}

.block-hint {
  font-size: 12.5px;
  color: var(--text-3);
  line-height: 1.6;
  margin-top: -6px;
}

.field {
  display: flex;
  flex-direction: column;
  gap: 5px;
  min-width: 0;
}

.field > label {
  font-size: 12.5px;
  font-weight: 500;
  color: var(--text-2);
}

.grid-2 {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 12px;
}

.warn-note {
  display: flex;
  align-items: flex-start;
  gap: 6px;
  font-size: 12.5px;
  color: var(--warning);
  line-height: 1.55;
}

.warn-note svg {
  flex: none;
  margin-top: 2px;
}

.row-end {
  display: flex;
  justify-content: flex-end;
}

.info {
  margin: 0;
  display: flex;
  flex-direction: column;
  gap: 0;
}

.info-row {
  display: flex;
  align-items: center;
  gap: 14px;
  padding: 8px 0;
  border-bottom: 1px dashed var(--border);
  min-width: 0;
}

.info-row:last-child {
  border-bottom: none;
}

.info-row dt {
  flex: none;
  width: 118px;
  font-size: 12.5px;
  color: var(--text-3);
}

.info-row dd {
  margin: 0;
  font-size: 12.5px;
  color: var(--text);
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
}

.mono {
  font-family: var(--font-mono);
}

@media (max-width: 460px) {
  .grid-2 {
    grid-template-columns: 1fr;
  }

  .info-row {
    flex-direction: column;
    align-items: flex-start;
    gap: 2px;
  }

  .info-row dt {
    width: auto;
  }
}
</style>
