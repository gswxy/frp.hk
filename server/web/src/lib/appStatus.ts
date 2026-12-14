/*
 * Derive the user-facing status of a published app from device + live state.
 * Precedence: paused > device offline > config syncing > running states.
 */

import type { AppView, DeviceView } from '@/api/types'
import type { MessageKey } from '@/i18n'

export type AppStatusKind =
  | 'running'
  | 'paused'
  | 'device_offline'
  | 'syncing'
  | 'error'
  | 'local_error'
  | 'unknown'

/** Icon names used by status badges (subset of the AppIcon set). */
export type StatusIcon =
  | 'check-circle'
  | 'pause'
  | 'device'
  | 'clock'
  | 'warning'
  | 'question'

export interface AppStatusMeta {
  kind: AppStatusKind
  labelKey: MessageKey
  descKey: MessageKey
  /** Badge tone: success / warning / danger / neutral / info */
  tone: 'success' | 'warning' | 'danger' | 'neutral' | 'info'
  icon: StatusIcon
}

export function appStatus(app: AppView, device: DeviceView | undefined): AppStatusMeta {
  if (!app.enabled) {
    return {
      kind: 'paused',
      labelKey: 'app.statusPaused',
      descKey: 'app.statusPausedDesc',
      tone: 'warning',
      icon: 'pause',
    }
  }
  if (!device || device.revoked || !device.online) {
    return {
      kind: 'device_offline',
      labelKey: 'app.statusDeviceOffline',
      descKey: 'app.statusDeviceOfflineDesc',
      tone: 'neutral',
      icon: 'device',
    }
  }
  if (device.applied_version < device.config_version) {
    return {
      kind: 'syncing',
      labelKey: 'app.statusSyncing',
      descKey: 'app.statusSyncingDesc',
      tone: 'info',
      icon: 'clock',
    }
  }
  const st = app.status
  if (st.state === 'error') {
    return {
      kind: 'error',
      labelKey: 'app.statusError',
      descKey: 'app.statusErrorDesc',
      tone: 'danger',
      icon: 'warning',
    }
  }
  if (st.state === 'running' && st.local_ok) {
    return {
      kind: 'running',
      labelKey: 'app.statusRunning',
      descKey: 'app.statusRunningDesc',
      tone: 'success',
      icon: 'check-circle',
    }
  }
  if (st.state === 'running' && !st.local_ok) {
    return {
      kind: 'local_error',
      labelKey: 'app.statusLocalError',
      descKey: 'app.statusLocalErrorDesc',
      tone: 'danger',
      icon: 'warning',
    }
  }
  return {
    kind: 'unknown',
    labelKey: 'app.statusUnknown',
    descKey: 'app.statusUnknownDesc',
    tone: 'neutral',
    icon: 'question',
  }
}

/** Short badge text for a device row. */
export type DeviceStatusKind = 'online' | 'offline' | 'revoked' | 'syncing'

export function deviceStatus(d: DeviceView): DeviceStatusKind {
  if (d.revoked) return 'revoked'
  if (!d.online) return 'offline'
  if (d.applied_version < d.config_version) return 'syncing'
  return 'online'
}

export const deviceStatusMeta: Record<
  DeviceStatusKind,
  { labelKey: MessageKey; tone: AppStatusMeta['tone']; icon: StatusIcon }
> = {
  online: { labelKey: 'device.cardOnline', tone: 'success', icon: 'check-circle' },
  offline: { labelKey: 'device.cardOffline', tone: 'neutral', icon: 'device' },
  revoked: { labelKey: 'device.cardRevoked', tone: 'danger', icon: 'warning' },
  syncing: { labelKey: 'device.syncingChip', tone: 'info', icon: 'clock' },
}
