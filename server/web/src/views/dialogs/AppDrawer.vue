<script setup lang="ts">
/*
 * App drawer: a 3-step wizard for creation (device → what → access) and a
 * flat form for editing. STCP secrets are shown exactly once, after creation.
 */
import { computed, ref, watch } from 'vue'

import { apiCreateApp, apiUpdateApp, type AppCreatePayload, type AppUpdatePayload } from '@/api/client'
import type { AppKind, AppView } from '@/api/types'
import AppIcon, { type IconName } from '@/components/AppIcon.vue'
import BaseDrawer from '@/components/BaseDrawer.vue'
import CodeCopy from '@/components/CodeCopy.vue'
import { refreshOverview, store } from '@/lib/store'
import { toastError, toastSuccess } from '@/lib/toast'
import { t } from '@/i18n'

const props = defineProps<{ open: boolean; app: AppView | null }>()
const emit = defineEmits<{ (e: 'update:open', value: boolean): void }>()

/** Writable computed bound to the parent's v-model:open. */
const open = computed({
  get: () => props.open,
  set: (value: boolean) => emit('update:open', value),
})

type TemplateId = 'minecraft' | 'terraria' | 'web' | 'rdp' | 'ssh' | 'ai' | 'custom'
type AccessMode = 'public' | 'invite'
type PublicKind = Extract<AppKind, 'tcp' | 'udp' | 'http' | 'tls'>

type TplLabelKey =
  | 'wizard.tplMinecraft'
  | 'wizard.tplTerraria'
  | 'wizard.tplWeb'
  | 'wizard.tplRdp'
  | 'wizard.tplSsh'
  | 'wizard.tplAi'
  | 'wizard.tplCustom'

type TplDescKey =
  | 'wizard.tplMinecraftDesc'
  | 'wizard.tplTerrariaDesc'
  | 'wizard.tplWebDesc'
  | 'wizard.tplRdpDesc'
  | 'wizard.tplSshDesc'
  | 'wizard.tplAiDesc'
  | 'wizard.tplCustomDesc'

interface TemplateDef {
  id: TemplateId
  icon: IconName
  labelKey: TplLabelKey
  descKey: TplDescKey
  name: string
  port: number | null
  kind: PublicKind
}

const STEP_LABEL_KEYS = ['wizard.stepDevice', 'wizard.stepWhat', 'wizard.stepAccess'] as const

const TEMPLATES: TemplateDef[] = [
  { id: 'minecraft', icon: 'terminal', labelKey: 'wizard.tplMinecraft', descKey: 'wizard.tplMinecraftDesc', name: 'Minecraft', port: 25565, kind: 'tcp' },
  { id: 'terraria', icon: 'terminal', labelKey: 'wizard.tplTerraria', descKey: 'wizard.tplTerrariaDesc', name: 'Terraria', port: 7777, kind: 'tcp' },
  { id: 'web', icon: 'globe', labelKey: 'wizard.tplWeb', descKey: 'wizard.tplWebDesc', name: '', port: 80, kind: 'http' },
  { id: 'rdp', icon: 'monitor', labelKey: 'wizard.tplRdp', descKey: 'wizard.tplRdpDesc', name: '', port: 3389, kind: 'tcp' },
  { id: 'ssh', icon: 'terminal', labelKey: 'wizard.tplSsh', descKey: 'wizard.tplSshDesc', name: 'SSH', port: 22, kind: 'tcp' },
  { id: 'ai', icon: 'grid', labelKey: 'wizard.tplAi', descKey: 'wizard.tplAiDesc', name: '', port: 11434, kind: 'tcp' },
  { id: 'custom', icon: 'settings', labelKey: 'wizard.tplCustom', descKey: 'wizard.tplCustomDesc', name: '', port: null, kind: 'tcp' },
]

// ---- wizard state ---------------------------------------------------------

const step = ref(1)
const deviceId = ref('')
const templateId = ref<TemplateId>('minecraft')
const name = ref('')
const localAddr = ref('')
const accessMode = ref<AccessMode>('public')
const protocol = ref<PublicKind>('tcp')
const subdomain = ref('')
const domains = ref('')
const remotePort = ref('')
const maxMbps = ref('')
const health = ref(false)
const smartDirect = ref(false)
const submitting = ref(false)
const formError = ref('')

const created = ref<{ app: AppView; secret?: string } | null>(null)
const secretSaved = ref(false)

const isEdit = computed(() => !!props.app)

watch(open, (isOpen) => {
  if (!isOpen) return
  step.value = 1
  deviceId.value = ''
  templateId.value = 'minecraft'
  name.value = ''
  localAddr.value = ''
  accessMode.value = 'public'
  protocol.value = 'tcp'
  subdomain.value = ''
  domains.value = ''
  remotePort.value = ''
  maxMbps.value = ''
  health.value = false
  smartDirect.value = false
  submitting.value = false
  formError.value = ''
  created.value = null
  secretSaved.value = false

  if (props.app) {
    // edit mode: prefill from the app
    const a = props.app
    deviceId.value = a.device_id
    name.value = a.name
    localAddr.value = a.local_addr
    protocol.value = (a.kind === 'stcp' ? 'tcp' : a.kind) as PublicKind
    accessMode.value = a.kind === 'stcp' ? 'invite' : 'public'
    subdomain.value = a.subdomain ?? ''
    domains.value = (a.domains ?? []).join(', ')
    remotePort.value = a.remote_port ? String(a.remote_port) : ''
    maxMbps.value = ''
    health.value = false
    smartDirect.value = a.p2p_enabled ?? false
    void refreshOverview().then(() => {
      const fresh = store.apps.find((x) => x.id === a.id)
      if (fresh) {
        // store does not carry max_mbps/health in AppView; keep user defaults
        remotePort.value = fresh.remote_port ? String(fresh.remote_port) : ''
      }
    })
  }
})

function pickTemplate(id: TemplateId): void {
  templateId.value = id
  const tpl = TEMPLATES.find((x) => x.id === id)
  if (!tpl) return
  // templates without a fixed name default to their (localized) label,
  // except "custom" which stays blank for the user to fill
  if (tpl.name) name.value = tpl.name
  else if (id !== 'custom') name.value = t(tpl.labelKey)
  if (tpl.port !== null) localAddr.value = `127.0.0.1:${tpl.port}`
  if (id === 'web') protocol.value = 'http'
  else if (id !== 'custom') protocol.value = tpl.kind
}

const selectableDevices = computed(() => store.devices.filter((d) => !d.revoked))

const host = computed(
  () => store.serverInfo?.public_host?.trim() || window.location.hostname
)

const previewText = computed(() => {
  if (accessMode.value === 'invite') return t('app.stcpNoAddress')
  if (protocol.value === 'http') {
    const base = store.serverInfo?.subdomain_host
    if (!subdomain.value.trim()) return base ? `${t('wizard.subdomainPlaceholder')} .${base}` : ''
    return base ? `${subdomain.value.trim()}.${base}` : subdomain.value.trim()
  }
  const port = remotePort.value.trim()
  return port ? `${host.value}:${port}` : `${host.value}:${t('wizard.addressPreviewAuto')}`
})

const protocols = computed(() => [
  { id: 'tcp' as const, label: t('app.kindTcp') },
  { id: 'udp' as const, label: t('app.kindUdp') },
  { id: 'http' as const, label: t('app.kindHttp') },
  { id: 'tls' as const, label: t('app.kindTls') },
])

function parsePort(value: string): number | null {
  if (!value.trim()) return null
  const n = Number(value)
  if (!Number.isInteger(n) || n < 1 || n > 65535) return NaN
  return n
}

function step3Valid(): boolean {
  if (accessMode.value === 'invite') return true
  if (protocol.value === 'http' && !subdomain.value.trim() && !domains.value.trim()) return false
  const rp = parsePort(remotePort.value)
  if (Number.isNaN(rp)) return false
  const mb = parsePort(maxMbps.value)
  return !Number.isNaN(mb)
}

function next(): void {
  formError.value = ''
  if (step.value === 1) {
    if (!deviceId.value) return
    step.value = 2
    return
  }
  if (step.value === 2) {
    if (!name.value.trim()) {
      formError.value = t('wizard.validationName')
      return
    }
    if (!localAddr.value.trim()) {
      formError.value = t('wizard.validationAddr')
      return
    }
    step.value = 3
  }
}

function back(): void {
  formError.value = ''
  if (step.value > 1) step.value -= 1
}

function parseDomains(): string[] {
  return domains.value
    .split(/[,，\s]+/)
    .map((s) => s.trim().replace(/\.$/, ''))
    .filter(Boolean)
}

async function submitCreate(): Promise<void> {
  if (submitting.value || !step3Valid()) return
  formError.value = ''
  const kind: AppKind = accessMode.value === 'invite' ? 'stcp' : protocol.value
  const payload: AppCreatePayload = {
    device_id: deviceId.value,
    name: name.value.trim(),
    kind,
    local_addr: localAddr.value.trim(),
  }
  const rp = parsePort(remotePort.value)
  if (rp !== null && kind !== 'http' && kind !== 'stcp') payload.remote_port = rp
  if (kind === 'http') {
    if (subdomain.value.trim()) payload.subdomain = subdomain.value.trim()
    const ds = parseDomains()
    if (ds.length) payload.domains = ds
  }
  const mb = parsePort(maxMbps.value)
  if (mb !== null) payload.max_mbps = mb
  if (health.value) payload.health = true
  if (kind === 'http' && smartDirect.value) payload.p2p_enabled = true

  submitting.value = true
  try {
    const res = await apiCreateApp(payload)
    created.value = res
    secretSaved.value = false
    await refreshOverview()
  } catch (e) {
    toastError(e)
  } finally {
    submitting.value = false
  }
}

async function submitEdit(): Promise<void> {
  const a = props.app
  if (!a || submitting.value) return
  formError.value = ''
  if (!name.value.trim()) {
    formError.value = t('wizard.validationName')
    return
  }
  if (!localAddr.value.trim()) {
    formError.value = t('wizard.validationAddr')
    return
  }
  const rp = parsePort(remotePort.value)
  if (Number.isNaN(rp)) {
    formError.value = t('wizard.validationPort')
    return
  }
  const mb = parsePort(maxMbps.value)
  if (Number.isNaN(mb)) {
    formError.value = t('wizard.validationPort')
    return
  }
  if (a.kind === 'http' && !subdomain.value.trim() && !parseDomains().length) {
    formError.value = t('wizard.validationSubdomain')
    return
  }

  const payload: AppUpdatePayload = {}
  if (name.value.trim() !== a.name) payload.name = name.value.trim()
  if (localAddr.value.trim() !== a.local_addr) payload.local_addr = localAddr.value.trim()
  if (a.kind !== 'stcp' && a.kind !== 'http') {
    const current = a.remote_port || 0
    const desired = rp ?? 0
    if (desired !== current) payload.remote_port = desired
  }
  if (a.kind === 'http') {
    if ((subdomain.value.trim()) !== (a.subdomain ?? '')) payload.subdomain = subdomain.value.trim()
    const ds = parseDomains()
    const orig = a.domains ?? []
    if (JSON.stringify(ds) !== JSON.stringify(orig)) payload.domains = ds
  }
  // AppView does not expose max_mbps/health, so the edit form treats the
  // checkbox as authoritative (hint text explains this) and only sends a
  // bandwidth cap when the user typed one.
  if (mb !== null) payload.max_mbps = mb
  payload.health = health.value
  if (a.kind === 'http') {
    payload.p2p_enabled = smartDirect.value && !a.p2p_hide_origin
    payload.p2p_hide_origin = a.p2p_hide_origin ?? false
  }

  submitting.value = true
  try {
    await apiUpdateApp(a.id, payload)
    toastSuccess(t('toast.appSaved'))
    open.value = false
    await refreshOverview()
  } catch (e) {
    toastError(e)
  } finally {
    submitting.value = false
  }
}

function accessTextOf(app: AppView): string {
  if (app.kind === 'stcp') return ''
  if (app.kind === 'http') return app.access.url || app.access.host
  return app.access.port ? `${app.access.host}:${app.access.port}` : app.access.host
}

function done(): void {
  open.value = false
}
</script>

<template>
  <BaseDrawer v-model:open="open" :title="isEdit ? t('wizard.editTitle') : t('wizard.newTitle')" :persistent="!!created && !!created.secret && !secretSaved">
    <!-- ===================== success panel ===================== -->
    <div v-if="created" class="created">
      <div class="created-head">
        <span class="created-check"><AppIcon name="check-circle" :size="40" /></span>
        <h3 class="created-title">{{ t('wizard.createdTitle') }}</h3>
      </div>

      <template v-if="created.app.kind === 'stcp'">
        <p class="created-hint">{{ t('wizard.createdStcpHint') }}</p>
        <div class="secret-block">
          <p class="secret-label">{{ t('wizard.createdSecretLabel') }}</p>
          <CodeCopy v-if="created.secret" :text="created.secret" toast-key="toast.secretCopied" test-id="app-secret" />
          <p class="secret-warn">
            <AppIcon name="warning" :size="13" />
            {{ t('wizard.createdSecretOnce') }}
            {{ t('wizard.createdSecretSave') }}
          </p>
          <label class="checkbox">
            <input v-model="secretSaved" type="checkbox" />
            {{ t('wizard.savedConfirm') }}
          </label>
        </div>
      </template>

      <template v-else>
        <p class="created-hint">{{ t('wizard.createdAddressHint') }}</p>
        <CodeCopy :text="accessTextOf(created.app)" toast-key="toast.addressCopied" test-id="app-address" />
      </template>

      <button class="btn btn-primary btn-block" type="button" :disabled="!!created.secret && !secretSaved" @click="done">
        {{ t('wizard.doneBtn') }}
      </button>
    </div>

    <!-- ===================== edit form ===================== -->
    <form v-else-if="isEdit" class="form" @submit.prevent="submitEdit">
      <div class="field">
        <label for="app-name">{{ t('wizard.nameLabel') }}</label>
        <input id="app-name" v-model="name" class="input" type="text" :placeholder="t('wizard.namePlaceholder')" maxlength="64" />
      </div>
      <div class="field">
        <label for="app-addr">{{ t('wizard.localAddrLabel') }}</label>
        <input id="app-addr" v-model="localAddr" class="input mono" type="text" :placeholder="'127.0.0.1:80'" spellcheck="false" />
        <p class="hint">{{ t('wizard.localAddrHint') }}</p>
      </div>

      <template v-if="app && (app.kind === 'tcp' || app.kind === 'udp' || app.kind === 'tls')">
        <div class="field">
          <label for="app-rport">{{ t('wizard.advRemotePort') }} ({{ t('common.optional') }})</label>
          <input id="app-rport" v-model="remotePort" class="input mono" type="text" inputmode="numeric" :placeholder="t('wizard.advRemotePortHint')" />
          <p class="hint">{{ t('wizard.advRemotePortHint') }}</p>
        </div>
      </template>

      <template v-if="app && app.kind === 'http'">
        <div class="field">
          <label for="app-sub">{{ t('wizard.subdomainLabel') }}</label>
          <input id="app-sub" v-model="subdomain" class="input mono" type="text" :placeholder="t('wizard.subdomainPlaceholder')" spellcheck="false" />
          <p v-if="store.serverInfo?.subdomain_host" class="hint">
            {{ t('wizard.subdomainHint', { host: `${subdomain || '…'}.${store.serverInfo.subdomain_host}` }) }}
          </p>
        </div>
        <div class="field">
          <label for="app-domains">{{ t('wizard.domainsLabel') }} ({{ t('common.optional') }})</label>
          <textarea id="app-domains" v-model="domains" class="input" rows="2" :placeholder="t('wizard.domainsPlaceholder')" spellcheck="false" />
          <p class="hint">{{ t('wizard.domainsHint') }}</p>
        </div>
      </template>

      <div class="field">
        <label for="app-mbps">{{ t('wizard.advBandwidth') }} ({{ t('common.optional') }})</label>
        <input id="app-mbps" v-model="maxMbps" class="input mono" type="text" inputmode="numeric" :placeholder="t('wizard.advBandwidthHint')" />
        <p class="hint">{{ t('wizard.editMaxMbpsHint') }}</p>
      </div>

      <label class="checkbox">
        <input v-model="health" type="checkbox" />
        {{ t('wizard.advHealth') }}
      </label>
      <p class="hint">{{ t('wizard.editHealthHint') }}</p>

      <label v-if="app?.kind === 'http'" class="checkbox">
        <input v-model="smartDirect" type="checkbox" :disabled="app?.p2p_hide_origin" />
        {{ t('wizard.smartDirect') }}
      </label>
      <p v-if="app?.kind === 'http'" class="hint">
        {{ app?.p2p_hide_origin ? t('wizard.smartDirectHidden') : t('wizard.smartDirectHint') }}
      </p>

      <p v-if="formError" class="hint hint-danger" role="alert">{{ formError }}</p>

      <div class="form-actions">
        <button class="btn" type="button" @click="open = false">{{ t('common.cancel') }}</button>
        <button class="btn btn-primary" type="submit" :disabled="submitting">
          <span v-if="submitting" class="spinner" aria-hidden="true" />
          {{ submitting ? t('common.submitting') : t('wizard.saveBtn') }}
        </button>
      </div>
    </form>

    <!-- ===================== wizard ===================== -->
    <div v-else class="wizard">
      <div class="steps" aria-label="progress">
        <button
          v-for="n in 3"
          :key="n"
          class="step-dot"
          :class="{ active: step === n, done: step > n }"
          type="button"
          @click="n < step && (step = n)"
        >
          <span class="dot" />
          <span class="step-label">{{ t(STEP_LABEL_KEYS[n - 1]) }}</span>
        </button>
      </div>
      <p class="step-count">{{ t('wizard.stepCount', { n: step }) }}</p>

      <!-- step 1: device -->
      <div v-if="step === 1" class="step-body">
        <p class="step-hint">{{ t('wizard.chooseDeviceHint') }}</p>
        <div class="device-list">
          <button
            v-for="d in selectableDevices"
            :key="d.id"
            class="device-card"
            :class="{ selected: deviceId === d.id }"
            type="button"
            @click="deviceId = d.id"
          >
            <span class="device-glyph" :class="{ online: d.online }"><AppIcon name="device" :size="18" /></span>
            <span class="device-texts">
              <span class="device-name">{{ d.name }}</span>
              <span class="device-meta">{{ d.platform }} · {{ d.arch }}</span>
              <span v-if="!d.online" class="device-warn">
                <AppIcon name="warning" :size="12" />
                {{ t('wizard.deviceOfflineWarn') }}
              </span>
            </span>
            <span class="radio-dot" aria-hidden="true" />
          </button>
        </div>
      </div>

      <!-- step 2: what -->
      <div v-else-if="step === 2" class="step-body">
        <p class="step-hint">{{ t('wizard.chooseTemplate') }}</p>
        <div class="tpl-grid">
          <button
            v-for="tpl in TEMPLATES"
            :key="tpl.id"
            class="tpl-card"
            :class="{ selected: templateId === tpl.id }"
            type="button"
            @click="pickTemplate(tpl.id)"
          >
            <span class="tpl-icon"><AppIcon :name="tpl.icon" :size="17" /></span>
            <span class="tpl-name">{{ t(tpl.labelKey) }}</span>
            <span class="tpl-desc">{{ t(tpl.descKey) }}</span>
          </button>
        </div>

        <div class="field">
          <label for="wz-name">{{ t('wizard.nameLabel') }}</label>
          <input id="wz-name" v-model="name" class="input" type="text" :placeholder="t('wizard.namePlaceholder')" maxlength="64" />
        </div>
        <div class="field">
          <label for="wz-addr">{{ t('wizard.localAddrLabel') }}</label>
          <input id="wz-addr" v-model="localAddr" class="input mono" type="text" placeholder="127.0.0.1:25565" spellcheck="false" />
          <p class="hint">{{ t('wizard.localAddrHint') }}</p>
        </div>
      </div>

      <!-- step 3: access -->
      <div v-else class="step-body">
        <p class="step-hint">{{ t('wizard.accessTitle') }}</p>
        <div class="access-opts">
          <button
            class="access-card"
            :class="{ selected: accessMode === 'public' }"
            type="button"
            @click="accessMode = 'public'"
          >
            <span class="access-head">
              <AppIcon name="globeApp" :size="17" />
              <span class="access-title">{{ t('wizard.accessPublicTitle') }}</span>
            </span>
            <span class="access-desc">{{ t('wizard.accessPublicDesc') }}</span>
          </button>
          <button
            class="access-card"
            :class="{ selected: accessMode === 'invite' }"
            type="button"
            @click="accessMode = 'invite'"
          >
            <span class="access-head">
              <AppIcon name="key" :size="17" />
              <span class="access-title">{{ t('wizard.accessInviteTitle') }}</span>
            </span>
            <span class="access-desc">{{ t('wizard.accessInviteDesc') }}</span>
          </button>
        </div>

        <div v-if="accessMode === 'public'" class="field">
          <label>{{ t('wizard.protocolLabel') }}</label>
          <div class="seg tabs" role="group">
            <button
              v-for="p in protocols"
              :key="p.id"
              type="button"
              :aria-pressed="protocol === p.id"
              @click="protocol = p.id"
            >
              {{ p.label }}
            </button>
          </div>
        </div>

        <div v-if="accessMode === 'public' && protocol === 'http'" class="field">
          <label for="wz-sub">{{ t('wizard.subdomainLabel') }} ({{ t('common.optional') }})</label>
          <input id="wz-sub" v-model="subdomain" class="input mono" type="text" :placeholder="t('wizard.subdomainPlaceholder')" spellcheck="false" />
          <p v-if="store.serverInfo?.subdomain_host && subdomain" class="hint">
            {{ t('wizard.subdomainHint', { host: `${subdomain.trim()}.${store.serverInfo.subdomain_host}` }) }}
          </p>
        </div>

        <div v-if="previewText" class="preview">
          <span class="preview-label">{{ t('wizard.addressPreview') }}</span>
          <code>{{ previewText }}</code>
        </div>

        <label v-if="accessMode === 'public' && protocol === 'http'" class="checkbox">
          <input v-model="smartDirect" type="checkbox" />
          {{ t('wizard.smartDirect') }}
        </label>
        <p v-if="accessMode === 'public' && protocol === 'http'" class="hint">
          {{ t('wizard.smartDirectHint') }}
        </p>

        <details class="advanced">
          <summary>{{ t('common.advanced') }}</summary>
          <div class="adv-body">
            <div v-if="accessMode === 'public' && protocol !== 'http'" class="field">
              <label for="wz-rport">{{ t('wizard.advRemotePort') }} ({{ t('common.optional') }})</label>
              <input id="wz-rport" v-model="remotePort" class="input mono" type="text" inputmode="numeric" :placeholder="t('wizard.advRemotePortHint')" />
              <p class="hint">{{ t('wizard.advRemotePortHint') }}</p>
            </div>
            <div v-if="accessMode === 'public' && protocol === 'http'" class="field">
              <label for="wz-domains">{{ t('wizard.domainsLabel') }} ({{ t('common.optional') }})</label>
              <textarea id="wz-domains" v-model="domains" class="input" rows="2" :placeholder="t('wizard.domainsPlaceholder')" spellcheck="false" />
              <p class="hint">{{ t('wizard.domainsHint') }}</p>
            </div>
            <div class="field">
              <label for="wz-mbps">{{ t('wizard.advBandwidth') }} ({{ t('common.optional') }})</label>
              <input id="wz-mbps" v-model="maxMbps" class="input mono" type="text" inputmode="numeric" :placeholder="t('wizard.advBandwidthHint')" />
              <p class="hint">{{ t('wizard.advBandwidthHint') }}</p>
            </div>
            <label class="checkbox">
              <input v-model="health" type="checkbox" />
              {{ t('wizard.advHealth') }}
            </label>
            <p class="hint">{{ t('wizard.advHealthHint') }}</p>
          </div>
        </details>
      </div>

      <p v-if="formError" class="hint hint-danger" role="alert">{{ formError }}</p>

      <div class="wizard-foot">
        <button v-if="step > 1" class="btn" type="button" @click="back">
          {{ t('common.back') }}
        </button>
        <span class="spacer" />
        <button v-if="step < 3" class="btn btn-primary" type="button" :disabled="step === 1 && !deviceId" @click="next">
          {{ t('common.next') }}
          <AppIcon name="chevron-right" :size="14" />
        </button>
        <button
          v-else
          class="btn btn-primary"
          type="button"
          :disabled="submitting || !step3Valid()"
          @click="submitCreate"
        >
          <span v-if="submitting" class="spinner" aria-hidden="true" />
          {{ submitting ? t('common.submitting') : t('wizard.createBtn') }}
        </button>
      </div>
    </div>
  </BaseDrawer>
</template>

<style scoped>
.form,
.wizard,
.created {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.field {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.field > label {
  font-size: 13px;
  font-weight: 500;
  color: var(--text-2);
}

.form-actions {
  display: flex;
  justify-content: flex-end;
  gap: 10px;
  margin-top: 4px;
}

/* steps indicator */
.steps {
  display: flex;
  gap: 4px;
}

.step-dot {
  flex: 1;
  display: flex;
  align-items: center;
  gap: 7px;
  border: none;
  background: transparent;
  padding: 6px 4px;
  cursor: default;
  color: var(--text-3);
}

.step-dot.active {
  color: var(--text);
}

.step-dot.done {
  cursor: pointer;
}

.dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: var(--border-strong);
  flex: none;
  transition: background 0.15s ease;
}

.step-dot.active .dot {
  background: var(--primary);
  box-shadow: 0 0 0 4px var(--primary-soft);
}

.step-dot.done .dot {
  background: var(--primary);
}

.step-label {
  font-size: 12px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.step-count {
  font-size: 11.5px;
  color: var(--text-3);
  margin-top: -10px;
}

.step-hint {
  font-size: 13px;
  color: var(--text-2);
  margin-bottom: -4px;
}

/* step 1 devices */
.device-list {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.device-card {
  display: flex;
  align-items: flex-start;
  gap: 12px;
  text-align: left;
  padding: 12px;
  border: 1.5px solid var(--border);
  border-radius: var(--radius-s);
  background: var(--surface);
  cursor: pointer;
  transition: border-color 0.15s ease, background 0.15s ease;
}

.device-card:hover {
  border-color: var(--border-strong);
}

.device-card.selected {
  border-color: var(--primary);
  background: var(--primary-soft);
}

.device-glyph {
  width: 36px;
  height: 36px;
  border-radius: 9px;
  display: grid;
  place-items: center;
  flex: none;
  background: var(--surface-2);
  color: var(--text-3);
}

.device-glyph.online {
  color: var(--success);
  background: var(--success-soft);
}

.device-texts {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 1px;
}

.device-name {
  font-size: 13.5px;
  font-weight: 600;
}

.device-meta {
  font-size: 12px;
  color: var(--text-3);
}

.device-warn {
  display: flex;
  align-items: flex-start;
  gap: 5px;
  margin-top: 4px;
  font-size: 12px;
  color: var(--warning);
  line-height: 1.5;
}

.radio-dot {
  width: 18px;
  height: 18px;
  border-radius: 50%;
  border: 1.5px solid var(--border-strong);
  flex: none;
  margin-top: 8px;
  position: relative;
}

.device-card.selected .radio-dot {
  border-color: var(--primary);
}

.device-card.selected .radio-dot::after {
  content: '';
  position: absolute;
  inset: 3px;
  border-radius: 50%;
  background: var(--primary);
}

/* step 2 templates */
.tpl-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 8px;
}

.tpl-card {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 3px;
  text-align: left;
  padding: 12px;
  border: 1.5px solid var(--border);
  border-radius: var(--radius-s);
  background: var(--surface);
  cursor: pointer;
  transition: border-color 0.15s ease, background 0.15s ease;
}

.tpl-card:hover {
  border-color: var(--border-strong);
}

.tpl-card.selected {
  border-color: var(--primary);
  background: var(--primary-soft);
}

.tpl-icon {
  color: var(--text-2);
  margin-bottom: 2px;
}

.tpl-card.selected .tpl-icon {
  color: var(--primary);
}

.tpl-name {
  font-size: 13.5px;
  font-weight: 600;
}

.tpl-desc {
  font-size: 11.5px;
  color: var(--text-3);
  line-height: 1.45;
}

/* step 3 */
.access-opts {
  display: grid;
  grid-template-columns: 1fr;
  gap: 8px;
}

.access-card {
  display: flex;
  flex-direction: column;
  gap: 4px;
  text-align: left;
  padding: 12px;
  border: 1.5px solid var(--border);
  border-radius: var(--radius-s);
  background: var(--surface);
  cursor: pointer;
  transition: border-color 0.15s ease, background 0.15s ease;
}

.access-card:hover {
  border-color: var(--border-strong);
}

.access-card.selected {
  border-color: var(--primary);
  background: var(--primary-soft);
}

.access-head {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 13.5px;
  font-weight: 600;
}

.access-head svg {
  color: var(--text-2);
}

.access-card.selected .access-head svg {
  color: var(--primary);
}

.access-desc {
  font-size: 12px;
  color: var(--text-3);
  line-height: 1.55;
}

.tabs {
  align-self: flex-start;
  flex-wrap: wrap;
}

.preview {
  display: flex;
  align-items: center;
  gap: 10px;
  background: var(--surface-2);
  border: 1px dashed var(--border-strong);
  border-radius: var(--radius-s);
  padding: 10px 12px;
}

.preview-label {
  font-size: 12px;
  color: var(--text-3);
  flex: none;
}

.preview code {
  font-family: var(--font-mono);
  font-size: 12.5px;
  color: var(--text);
  word-break: break-all;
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
  padding: 4px 12px 14px;
  display: flex;
  flex-direction: column;
  gap: 12px;
  border-top: 1px solid var(--border);
  padding-top: 12px;
}

.wizard-foot {
  display: flex;
  align-items: center;
  gap: 10px;
  margin-top: auto;
  padding-top: 8px;
}

.spacer {
  flex: 1;
}

/* created */
.created {
  gap: 14px;
}

.created-head {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 8px;
  text-align: center;
  padding: 14px 0 4px;
}

.created-check {
  color: var(--success);
}

.created-title {
  font-size: 17px;
  font-weight: 700;
}

.created-hint {
  font-size: 13px;
  color: var(--text-2);
  text-align: center;
  line-height: 1.6;
}

.secret-block {
  display: flex;
  flex-direction: column;
  gap: 10px;
  background: var(--warning-soft);
  border: 1px solid color-mix(in srgb, var(--warning) 35%, transparent);
  border-radius: var(--radius-s);
  padding: 14px;
}

.secret-label {
  font-size: 13px;
  font-weight: 600;
  color: var(--warning);
}

.secret-warn {
  display: flex;
  align-items: flex-start;
  gap: 6px;
  font-size: 12.5px;
  color: var(--text-2);
  line-height: 1.6;
}

.secret-warn svg {
  flex: none;
  margin-top: 2px;
  color: var(--warning);
}
</style>
