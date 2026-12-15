// The UI and VPN extension run the same checks independently. Only a stable
// set of explicit private IPv4 peers may be included in the OS route table.
export interface CoreState {
  running: boolean;
  connected: boolean;
  mesh_active: boolean;
  virtual_ip: string;
  mtu: number;
  routes: string[];
  rx_packets: number;
  tx_packets: number;
  dropped: number;
}

export class MeshPlan {
  local: string;
  mtu: number;
  peers: string[];

  constructor(local: string, mtu: number, peers: string[]) {
    this.local = local;
    this.mtu = mtu;
    this.peers = peers;
  }

  approval(): string {
    return this.local + '|' + this.mtu.toString() + '|' + this.peers.join(',');
  }
}

function privateV4(address: string): boolean {
  const parts = address.split('.');
  if (parts.length !== 4) return false;
  for (const part of parts) {
    const octet = Number(part);
    if (!Number.isInteger(octet) || octet < 0 || octet > 255 || part !== octet.toString()) return false;
  }
  const first = Number(parts[0]);
  const second = Number(parts[1]);
  return first === 10 || (first === 172 && second >= 16 && second <= 31) ||
    (first === 192 && second === 168) || (first === 100 && second >= 64 && second <= 127);
}

export function approvedPlan(s: CoreState): MeshPlan {
  if (!s.running || !s.connected || !s.mesh_active || !privateV4(s.virtual_ip) ||
    !Number.isInteger(s.mtu) || s.mtu < 576 || s.mtu > 1500 ||
    !Array.isArray(s.routes) || s.routes.length === 0 || s.routes.length > 1024) {
    throw new Error('Invalid or unavailable network');
  }
  const peers: string[] = [];
  for (const route of s.routes) {
    if (!route.endsWith('/32')) throw new Error('Only host routes are allowed');
    const address = route.slice(0, -3);
    if (!privateV4(address) || address === s.virtual_ip || peers.indexOf(address) >= 0) {
      throw new Error('Invalid mesh peer');
    }
    peers.push(address);
  }
  peers.sort();
  return new MeshPlan(s.virtual_ip, s.mtu, peers);
}
