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

export interface WebStat {
  app_id: string
  sessions: number
  failed: number
  active: number
  bytes_direct: number
  rtt_ms?: number
  last_fallback?: string
}

export interface AppView {
  max_mbps: number
  health: boolean
  id: string
  device_id: string
  name: string
  kind: AppKind
  local_addr: string
  remote_port: number
  subdomain: string
  domains: string[]
  enabled: boolean
  p2p_enabled?: boolean
  p2p_hide_origin?: boolean
  access: AppAccess
  status: AppStatus
  web_stat?: WebStat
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

// ---- hybrid kernel: mesh + direct paths ---------------------------------

export interface MeshMemberView {
  device_id: string
  device_name: string
  virtual_ip: string
  online: boolean
  routes: string[] | null
}

export interface MeshACLRule {
  source_peer?: string
  dest_cidr?: string
  proto?: string
  port?: number
  action: 'allow' | 'deny'
}

export interface MeshView {
  enabled: boolean
  network_id: string
  cidr: string
  mtu: number
  relay_only: boolean
  members: MeshMemberView[] | null
  acls: MeshACLRule[] | null
}

export interface PathInfo {
  nat_class: string
  has_v6: boolean
  public_v4?: string
  public_v6?: string
}

export interface PeerState {
  peer_id: string
  purpose: string
  path: string
  rtt_ms?: number
  bytes_in?: number
  bytes_out?: number
  state: string
  reason?: string
}

export interface DirectStats {
  paths: Record<string, PathInfo>
  peers: Record<string, PeerState[]>
  web: Record<string, WebStat>
  relay: { grants: number; active_relay_half_bridges: number }
}
