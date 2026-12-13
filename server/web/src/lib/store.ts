/*
 * Central console state: session flag, overview data, live stats and the
 * pollers (overview 5s, live stats 2s — paused while the tab is hidden).
 */

import { computed, reactive } from 'vue'

import {
  apiLogout,
  apiMeshGet,
  apiOverview,
  apiServerInfo,
  apiStatsDirect,
  apiStatsLive,
  apiState,
  ApiError,
} from '@/api/client'
import type {
  AppStatus,
  AppView,
  DeviceView,
  DirectStats,
  MeshView,
  Overview,
  ServerInfo,
  StatsLive,
  VisitorView,
} from '@/api/types'

interface ConsoleState {
  booted: boolean
  setupRequired: boolean
  authed: boolean
  version: string
  fingerprint: string
  devices: DeviceView[]
  apps: AppView[]
  visitors: VisitorView[]
  serverInfo: ServerInfo | null
  lastRefreshed: number
  mesh: MeshView | null
  direct: DirectStats | null
}

export const store = reactive<ConsoleState>({
  booted: false,
  setupRequired: false,
  authed: false,
  version: '',
  fingerprint: '',
  devices: [],
  apps: [],
  visitors: [],
  serverInfo: null,
  lastRefreshed: 0,
  mesh: null,
  direct: null,
})

let onUnauthorized: (() => void) | null = null

export function setUnauthorizedHandler(fn: () => void): void {
  onUnauthorized = fn
}

/** Fetch the public server state; decides between /setup and the app. */
export async function bootState(): Promise<ServerInfo | void> {
  const st = await apiState()
  store.booted = true
  store.setupRequired = st.setup_required
  store.version = st.version
  store.fingerprint = st.fingerprint
}

export function handleAuthFailure(e: unknown): void {
  if (e instanceof ApiError && (e.code === 'auth.required' || e.status === 401)) {
    store.authed = false
    if (onUnauthorized) onUnauthorized()
  }
}

export async function refreshOverview(): Promise<void> {
  try {
    const o: Overview = await apiOverview()
    store.devices = o.devices
    store.apps = o.apps
    store.visitors = o.visitors
    store.authed = true
    store.lastRefreshed = Date.now()
  } catch (e) {
    handleAuthFailure(e)
  }
}

const liveStats = reactive<Record<string, AppStatus>>({})

export async function refreshStats(): Promise<void> {
  try {
    const s: StatsLive = await apiStatsLive()
    for (const key of Object.keys(liveStats)) delete liveStats[key]
    Object.assign(liveStats, s.apps)
  } catch (e) {
    handleAuthFailure(e)
  }
}

export function useLiveStats(): Record<string, AppStatus> {
  return liveStats
}

export async function refreshServerInfo(): Promise<void> {
  try {
    store.serverInfo = await apiServerInfo()
  } catch (e) {
    handleAuthFailure(e)
  }
}

/** Mesh state + direct-path stats: slower cadence than live traffic. */
export async function refreshKernelState(): Promise<void> {
  try {
    const [mesh, direct] = await Promise.all([apiMeshGet(), apiStatsDirect()])
    store.mesh = mesh
    store.direct = direct
  } catch (e) {
    handleAuthFailure(e)
  }
}

/** Probe whether a session cookie exists (used by the login view). */
export async function probeAuth(): Promise<boolean> {
  await refreshOverview()
  return store.authed
}

// ---- polling -----------------------------------------------------------

const OVERVIEW_MS = 5000
const STATS_MS = 2000
const KERNEL_MS = 8000

let overviewTimer = 0
let statsTimer = 0
let kernelTimer = 0
let pollDepth = 0

function tickOverview(): void {
  if (document.hidden) return
  void refreshOverview()
}

function tickStats(): void {
  if (document.hidden) return
  void refreshStats()
}

function tickKernel(): void {
  if (document.hidden) return
  void refreshKernelState()
}

function onVisibility(): void {
  if (!document.hidden && pollDepth > 0) {
    void refreshOverview()
    void refreshStats()
    void refreshKernelState()
  }
}

export function startPolling(): void {
  pollDepth += 1
  if (pollDepth > 1) return
  void refreshOverview()
  void refreshStats()
  void refreshKernelState()
  overviewTimer = window.setInterval(tickOverview, OVERVIEW_MS)
  statsTimer = window.setInterval(tickStats, STATS_MS)
  kernelTimer = window.setInterval(tickKernel, KERNEL_MS)
  document.addEventListener('visibilitychange', onVisibility)
}

export function stopPolling(): void {
  pollDepth = Math.max(0, pollDepth - 1)
  if (pollDepth > 0) return
  if (overviewTimer) window.clearInterval(overviewTimer)
  if (statsTimer) window.clearInterval(statsTimer)
  if (kernelTimer) window.clearInterval(kernelTimer)
  overviewTimer = 0
  statsTimer = 0
  kernelTimer = 0
  document.removeEventListener('visibilitychange', onVisibility)
}

export async function logout(): Promise<void> {
  stopPolling()
  store.authed = false
  try {
    await apiLogout()
  } catch {
    /* cookie may already be gone */
  }
}

// ---- derived helpers -----------------------------------------------------

export function deviceById(id: string): DeviceView | undefined {
  return store.devices.find((d) => d.id === id)
}

export function deviceName(id: string): string {
  return deviceById(id)?.name ?? id
}

export const stcpApps = computed<AppView[]>(() => store.apps.filter((a) => a.kind === 'stcp'))

export const onlineDeviceCount = computed<number>(
  () => store.devices.filter((d) => d.online && !d.revoked).length
)
