/*
 * API data types — mirror the server's JSON contract (server/api.go).
 * Do not rename fields; these names are load-bearing.
 */

export type AppKind = 'tcp' | 'udp' | 'http' | 'tls' | 'stcp'

export interface DeviceView {
  id: string
  name: string
  platform: string
  arch: string
  version: string
  note: string
  online: boolean
  rtt_ms: number
  config_version: number
  applied_version: number
  last_seen: number
  created_at: number
  revoked: boolean
}

export interface AppAccess {
  host: string
  port?: number
  url?: string
  https: boolean
}

export interface AppStatus {
  conns_active: number
  conns_total: number
  bytes_in: number
  bytes_out: number
  state: string
  local_ok: boolean
  last_error?: string
}

export interface AppView {
  id: string
  device_id: string
  name: string
  kind: AppKind
  local_addr: string
  remote_port: number
  subdomain: string
  domains: string[]
  enabled: boolean
  access: AppAccess
  status: AppStatus
  created_at: number
}

export interface VisitorView {
  id: string
  device_id: string
  device_name: string
  name: string
  target_device_id: string
  target_app_name: string
  bind_addr: string
  local_port: number
  enabled: boolean
  created_at: number
}

export interface Overview {
  devices: DeviceView[]
  apps: AppView[]
  visitors: VisitorView[]
}

export interface StatsLive {
  apps: Record<string, AppStatus>
  now: number
}

export interface ServerState {
  setup_required: boolean
  version: string
  fingerprint: string
}

export interface ServerInfo {
  version: string
  fingerprint: string
  control_bind: string
  web_bind: string
  vhost_http: string
  vhost_https: string
  subdomain_host: string
  public_host: string
  data_dir: string
}

export interface EnrollTokenView {
  token: string
  expires_at: number
}
