/*
 * Minimal same-origin API client.
 * - every non-GET request carries the X-FRPHK-Requested-By CSRF header
 * - non-2xx responses throw ApiError with the stable error code
 */

import type {
  AppKind,
  AppView,
  DirectStats,
  EnrollTokenView,
  MeshACLRule,
  MeshView,
  Overview,
  ServerInfo,
  ServerState,
  StatsLive,
} from './types'

export class ApiError extends Error {
  readonly code: string
  readonly status: number
  /** Technical detail from the server; never shown as the primary message. */
  readonly detail: string

  constructor(status: number, code: string, detail: string) {
    super(detail || code)
    this.name = 'ApiError'
    this.status = status
    this.code = code
    this.detail = detail
  }
}

async function request<T>(
  method: 'GET' | 'POST' | 'DELETE',
  path: string,
  body?: unknown
): Promise<T> {
  const init: RequestInit = {
    method,
    headers: {} as Record<string, string>,
    credentials: 'same-origin',
  }
  if (method !== 'GET') {
    ;(init.headers as Record<string, string>)['X-FRPHK-Requested-By'] = 'console'
  }
  if (body !== undefined) {
    ;(init.headers as Record<string, string>)['Content-Type'] = 'application/json'
    init.body = JSON.stringify(body)
  }

  let res: Response
  try {
    res = await fetch(path, init)
  } catch {
    throw new ApiError(0, 'network.unreachable', 'request failed')
  }

  if (!res.ok) {
    let code = 'internal.error'
    let detail = ''
    try {
      const data = (await res.json()) as { error?: { code?: string; message?: string } }
      if (data && data.error) {
        if (typeof data.error.code === 'string' && data.error.code) code = data.error.code
        if (typeof data.error.message === 'string') detail = data.error.message
      }
    } catch {
      /* keep fallback code */
    }
    throw new ApiError(res.status, code, detail)
  }

  return (await res.json()) as T
}

// ---- unauthenticated -------------------------------------------------------

export const apiState = () => request<ServerState>('GET', '/api/state')

export const apiSetup = (code: string, password: string) =>
  request<{ ok: true }>('POST', '/api/setup', { code, password })

export const apiLogin = (password: string) =>
  request<{ ok: true }>('POST', '/api/login', { password })

export const apiLogout = () => request<{ ok: true }>('POST', '/api/logout')

// ---- data ------------------------------------------------------------------

export const apiOverview = () => request<Overview>('GET', '/api/overview')

export const apiStatsLive = () => request<StatsLive>('GET', '/api/stats/live')

export const apiServerInfo = () => request<ServerInfo>('GET', '/api/server-info')

// ---- devices ----------------------------------------------------------------

export const apiCreateEnrollToken = () =>
  request<EnrollTokenView>('POST', '/api/devices/token', {})

export const apiRenameDevice = (id: string, name: string) =>
  request<{ ok: true }>('POST', `/api/devices/${encodeURIComponent(id)}/rename`, { name })

export const apiRevokeDevice = (id: string) =>
  request<{ ok: true }>('POST', `/api/devices/${encodeURIComponent(id)}/revoke`, {})

export const apiDeleteDevice = (id: string) =>
  request<{ ok: true }>('DELETE', `/api/devices/${encodeURIComponent(id)}`)

// ---- apps -------------------------------------------------------------------

export interface AppCreatePayload {
  device_id: string
  name: string
  kind: AppKind
  local_addr: string
  remote_port?: number
  subdomain?: string
  domains?: string[]
  secret?: string
  max_mbps?: number
  health?: boolean
  p2p_enabled?: boolean
  p2p_hide_origin?: boolean
}

export const apiCreateApp = (
  payload: AppCreatePayload
) => request<{ app: AppView; secret?: string }>('POST', '/api/apps', payload)

export interface AppUpdatePayload {
  name?: string
  local_addr?: string
  remote_port?: number | null
  subdomain?: string | null
  domains?: string[] | null
  max_mbps?: number | null
  health?: boolean
  p2p_enabled?: boolean
  p2p_hide_origin?: boolean
}

export const apiUpdateApp = (id: string, payload: AppUpdatePayload) =>
  request<{ app: AppView }>('POST', `/api/apps/${encodeURIComponent(id)}`, payload)

export const apiAppEnable = (id: string, enabled: boolean) =>
  request<{ ok: true }>(
    'POST',
    `/api/apps/${encodeURIComponent(id)}/${enabled ? 'enable' : 'disable'}`,
    {}
  )

export const apiDeleteApp = (id: string) =>
  request<{ ok: true }>('DELETE', `/api/apps/${encodeURIComponent(id)}`)

// ---- visitors ----------------------------------------------------------------

export interface VisitorCreatePayload {
  secret: string
  device_id: string
  name: string
  target_device_id: string
  target_app_id: string
  local_port: number
  bind_addr?: string
}

export const apiCreateVisitor = (payload: VisitorCreatePayload) =>
  request<{ ok: true }>('POST', '/api/visitors', payload)

export const apiUpdateVisitor = (
  id: string,
  payload: { name?: string; local_port?: number }
) => request<{ ok: true }>('POST', `/api/visitors/${encodeURIComponent(id)}`, payload)

export const apiVisitorEnable = (id: string, enabled: boolean) =>
  request<{ ok: true }>(
    'POST',
    `/api/visitors/${encodeURIComponent(id)}/${enabled ? 'enable' : 'disable'}`,
    {}
  )

export const apiDeleteVisitor = (id: string) =>
  request<{ ok: true }>('DELETE', `/api/visitors/${encodeURIComponent(id)}`)

// ---- settings -----------------------------------------------------------------

export const apiSaveSettings = (payload: {
  public_host?: string
  subdomain_host?: string
  vhost_http_bind?: string
  vhost_https_bind?: string
}) => request<{ ok: true }>('POST', '/api/settings', payload)

export const apiChangePassword = (current: string, newPassword: string) =>
  request<{ ok: true }>('POST', '/api/password', { current, new: newPassword })

// ---- hybrid kernel: mesh + direct paths -----------------------------------

export const apiMeshGet = () => request<MeshView>('GET', '/api/mesh')

export const apiMeshSetEnabled = (enabled: boolean) =>
  request<{ ok: true }>('POST', '/api/mesh/enabled', { enabled })

export const apiMeshSetParams = (params: { cidr?: string; mtu?: number; relay_only?: boolean }) =>
  request<{ ok: true }>('POST', '/api/mesh/params', params)

export const apiMeshSetACLs = (acls: MeshACLRule[]) =>
  request<{ ok: true }>('POST', '/api/mesh/acls', { acls })

export const apiMeshJoin = (deviceId: string) =>
  request<{ ok: true; virtual_ip: string }>('POST', '/api/mesh/members', {
    device_id: deviceId,
  })

export const apiMeshLeave = (deviceId: string) =>
  request<{ ok: true }>('DELETE', `/api/mesh/members/${encodeURIComponent(deviceId)}`)

export const apiMeshSetRoutes = (deviceId: string, subnets: string[]) =>
  request<{ ok: true }>('POST', `/api/mesh/members/${encodeURIComponent(deviceId)}/routes`, {
    subnets,
  })

export const apiStatsDirect = () => request<DirectStats>('GET', '/api/stats/direct')
