<script setup lang="ts">
/*
 * Virtual network (mesh) management: enable/disable, members, gateway
 * subnets and the live direct-connection panel. All data comes from the
 * server's real state — nothing here is decorative.
 */
import { computed, ref } from 'vue'

import {
  apiMeshJoin,
  apiMeshLeave,
  apiMeshSetEnabled,
  apiMeshSetParams,
  apiMeshSetRoutes,
} from '@/api/client'
import { refreshKernelState, store } from '@/lib/store'
import { formatBytes } from '@/lib/format'
import { t } from '@/i18n'
import { toastError } from '@/lib/toast'
import AppIcon from '@/components/AppIcon.vue'
import StatusBadge from '@/components/StatusBadge.vue'

const busy = ref(false)
const joiningDevice = ref('')
const routesDraft = ref<Record<string, string>>({})

const mesh = computed(() => store.mesh)
const members = computed(() => mesh.value?.members ?? [])
const direct = computed(() => store.direct)

const joinableDevices = computed(() =>
  store.devices.filter(
    (d) => !d.revoked && !members.value.some((m) => m.device_id === d.id)
  )
)

const peerLinks = computed(() => {
  const out: { device: string; peer: string; path: string; state: string; rtt?: number; reason?: string }[] = []
  const peers = direct.value?.peers ?? {}
  for (const [device, list] of Object.entries(peers)) {
    for (const p of list) {
      out.push({ device, peer: p.peer_id, path: p.path, state: p.state, rtt: p.rtt_ms, reason: p.reason })
    }
  }
  return out
})

const webApps = computed(() =>
  store.apps.filter((a) => a.p2p_enabled && a.web_stat)
)

async function withBusy(fn: () => Promise<unknown>): Promise<void> {
  if (busy.value) return
  busy.value = true
  try {
    await fn()
    await refreshKernelState()
  } catch (e) {
    toastError(e)
  } finally {
    busy.value = false
  }
}

function toggleEnabled(): void {
  const next = !(mesh.value?.enabled ?? false)
  void withBusy(() => apiMeshSetEnabled(next))
}

function join(): void {
  const id = joiningDevice.value
  if (!id) return
  void withBusy(async () => {
    await apiMeshJoin(id)
    joiningDevice.value = ''
  })
}

function leave(id: string): void {
  void withBusy(() => apiMeshLeave(id))
}

function setRelayOnly(next: boolean): void {
  void withBusy(() => apiMeshSetParams({ relay_only: next }))
}

function saveRoutes(memberDeviceId: string): void {
  const draft = (routesDraft.value[memberDeviceId] ?? '').trim()
  const subnets = draft
    .split(/[,\n]/)
    .map((s) => s.trim())
    .filter(Boolean)
  void withBusy(() => apiMeshSetRoutes(memberDeviceId, subnets))
}
</script>

<template>
  <section class="card mesh">
    <div class="mesh-head">
      <div>
        <h2 class="section-title">{{ t('mesh.title') }}</h2>
        <p class="section-sub">{{ t('mesh.sub') }}</p>
      </div>
      <div class="head-actions">
        <StatusBadge
          :tone="mesh?.enabled ? 'success' : 'neutral'"
          :label="mesh?.enabled ? t('mesh.enable') : t('mesh.disable')"
          dot
        />
        <button class="btn" type="button" :disabled="busy" @click="toggleEnabled">
          {{ mesh?.enabled ? t('mesh.disable') : t('mesh.enable') }}
        </button>
      </div>
    </div>

    <template v-if="mesh?.enabled">
      <div class="meta-row">
        <span class="meta"><AppIcon name="network" :size="13" /> {{ mesh.cidr }}</span>
        <span class="meta">MTU {{ mesh.mtu }}</span>
        <label class="meta check">
          <input
            type="checkbox"
            :checked="mesh.relay_only"
            :disabled="busy"
            @change="setRelayOnly(($event.target as HTMLInputElement).checked)"
          />
          {{ t('mesh.relayOnly') }}
        </label>
      </div>

      <div v-if="members.length" class="members">
        <div v-for="m in members" :key="m.device_id" class="member">
          <div class="member-main">
            <span class="member-name">{{ m.device_name || m.device_id }}</span>
            <code class="member-ip">{{ m.virtual_ip }}</code>
            <StatusBadge
              :tone="m.online ? 'success' : 'neutral'"
              :label="m.online ? t('mesh.online') : t('mesh.offline')"
              dot
            />
          </div>
          <div class="member-routes">
            <span class="routes-label">{{ t('mesh.routes') }}</span>
            <code class="routes-value">{{ (m.routes ?? []).join(' ') || '—' }}</code>
            <input
              v-model="routesDraft[m.device_id]"
              class="routes-input"
              type="text"
              :placeholder="t('mesh.routesPlaceholder')"
            />
            <button class="btn small" type="button" :disabled="busy" @click="saveRoutes(m.device_id)">
              {{ t('mesh.routesSave') }}
            </button>
            <button class="btn small danger" type="button" :disabled="busy" @click="leave(m.device_id)">
              {{ t('mesh.remove') }}
            </button>
          </div>
        </div>
      </div>

      <div v-if="joinableDevices.length" class="join-row">
        <select v-model="joiningDevice" class="select">
          <option value="" disabled>{{ t('mesh.joinPick') }}</option>
          <option v-for="d in joinableDevices" :key="d.id" :value="d.id">
            {{ d.name || d.id }}
          </option>
        </select>
        <button class="btn" type="button" :disabled="!joiningDevice || busy" @click="join">
          {{ t('mesh.join') }}
        </button>
      </div>
    </template>

    <!-- Direct-connection truth panel: real counters only -->
    <div v-if="direct && (peerLinks.length || webApps.length)" class="direct">
      <h3 class="direct-title">{{ t('mesh.directTitle') }}</h3>
      <table class="direct-table">
        <thead>
          <tr>
            <th>{{ t('mesh.colPeer') }}</th>
            <th>{{ t('mesh.colPath') }}</th>
            <th>{{ t('mesh.colState') }}</th>
            <th>{{ t('mesh.colRtt') }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="(p, i) in peerLinks" :key="'p' + i">
            <td>{{ store.devices.find(d => d.id === p.peer)?.name || p.peer }}</td>
            <td>{{ p.path === 'direct' ? t('mesh.pathDirect') : t('mesh.pathRelay') }}</td>
            <td>{{ p.state }}</td>
            <td>{{ p.rtt ? p.rtt + ' ms' : '—' }}</td>
          </tr>
          <tr v-for="a in webApps" :key="'w' + a.id">
            <td>{{ a.name }} · {{ t('mesh.webSessions') }}</td>
            <td>{{ t('mesh.pathDirect') }}</td>
            <td>{{ a.web_stat!.active }} / {{ a.web_stat!.sessions }}</td>
            <td>{{ a.web_stat!.rtt_ms ? a.web_stat!.rtt_ms + ' ms' : '—' }}</td>
          </tr>
        </tbody>
      </table>
      <div v-if="webApps.length" class="direct-bytes">
        <template v-for="a in webApps" :key="'b' + a.id">
          <span class="meta">
            {{ a.name }}: {{ t('mesh.directBytes') }} {{ formatBytes(a.web_stat!.bytes_direct) }}
            <span v-if="a.web_stat!.last_fallback" class="fallback">
              · {{ t('mesh.lastFallback') }}: {{ a.web_stat!.last_fallback }}
            </span>
          </span>
        </template>
      </div>
    </div>
  </section>
</template>

<style scoped>
.mesh {
  padding: 20px;
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.mesh-head {
  display: flex;
  justify-content: space-between;
  align-items: flex-start;
  gap: 12px;
}

.head-actions {
  display: flex;
  align-items: center;
  gap: 10px;
}

.section-title {
  font-size: 15.5px;
  font-weight: 600;
}

.section-sub {
  margin-top: 3px;
  font-size: 12.5px;
  color: var(--text-3);
}

.meta-row {
  display: flex;
  gap: 16px;
  align-items: center;
  flex-wrap: wrap;
}

.meta {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  font-size: 12.5px;
  color: var(--text-2);
}

.check {
  cursor: pointer;
}

.members {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.member {
  border: 1px solid var(--border);
  border-radius: var(--radius-s);
  padding: 10px 12px;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.member-main {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
}

.member-name {
  font-weight: 600;
  font-size: 13.5px;
}

.member-ip {
  font-size: 12.5px;
  background: var(--surface-2);
  padding: 2px 8px;
  border-radius: 6px;
}

.member-routes {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.routes-label,
.routes-value {
  font-size: 12px;
  color: var(--text-3);
}

.routes-input {
  flex: 1;
  min-width: 180px;
}

.join-row {
  display: flex;
  gap: 10px;
}

.select {
  flex: 1;
}

.direct {
  border-top: 1px solid var(--border);
  padding-top: 12px;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.direct-title {
  font-size: 13.5px;
  font-weight: 600;
}

.direct-table {
  width: 100%;
  font-size: 12.5px;
  border-collapse: collapse;
}

.direct-table th {
  text-align: left;
  font-weight: 500;
  color: var(--text-3);
  padding: 4px 8px 4px 0;
}

.direct-table td {
  padding: 4px 8px 4px 0;
  border-top: 1px solid var(--border);
}

.direct-bytes {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.fallback {
  color: var(--text-3);
}

.btn.danger {
  color: var(--danger, #b3261e);
}
</style>
