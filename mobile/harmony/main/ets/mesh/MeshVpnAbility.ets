import { Want } from '@kit.AbilityKit';
import { vpnExtension, VpnExtensionAbility } from '@kit.NetworkKit';
import mesh from 'libfrphk.so';
import { approvedPlan, CoreState, MeshPlan } from './Policy';
import { publish } from './Activity';

function interfaceConfig(plan: MeshPlan): vpnExtension.VpnConfig {
  const routes: vpnExtension.RouteInfo[] = [];
  for (const ip of plan.peers) {
    routes.push({
      interface: '',
      destination: { address: { address: ip, family: 1 }, prefixLength: 32 },
      gateway: { address: '', family: 1 },
      hasGateway: false,
      isDefaultRoute: false
    });
  }
  return {
    addresses: [{ address: { address: plan.local, family: 1 }, prefixLength: 32 }],
    routes: routes,
    mtu: plan.mtu,
    isIPv4Accepted: true,
    isIPv6Accepted: false,
    isBlocking: false
  };
}

function delay(): Promise<void> {
  return new Promise<void>((resolve) => { setTimeout(() => resolve(), 1000); });
}

// API 22 is required for process protection and the first launch's Want
// parameters. A system restart without explicit approval fails closed.
export default class MeshVpnAbility extends VpnExtensionAbility {
  private closed: boolean = false;
  private ownsClient: boolean = false;
  private tunnel: vpnExtension.VpnConnection | undefined = undefined;

  onCreate(want: Want): void {
    this.run(want).catch(() => {
      this.shutdown('连接已停止，请重新检查授权和设备列表');
      const self: Want = { bundleName: this.context.applicationInfo.name, abilityName: 'MeshVpnAbility' };
      vpnExtension.stopVpnExtensionAbility(self).catch(() => this.report(false, '请在系统 VPN 设置中断开'));
    });
  }

  private report(active: boolean, text: string): void {
    try {
      publish(this.context.cacheDir, active, text);
    } catch {
      // A missing display snapshot is treated as stale by the UI.
    }
  }

  private async run(want: Want): Promise<void> {
    const approval = want.parameters?.approvedRoutes;
    if (typeof approval !== 'string' || approval.length === 0) throw new Error('No route approval');
    const connection = vpnExtension.createVpnConnection(this.context);
    await connection.protectProcessNet();
    if (this.closed) return;
    this.ownsClient = mesh.start(this.context.filesDir);
    if (!this.ownsClient) throw new Error('Cannot start mesh');
    const deadline = Date.now() + 30000;
    while (!this.closed) {
      const state = JSON.parse(mesh.status()) as CoreState;
      if (!state.running) throw new Error('Session ended');
      if (!state.connected || !state.mesh_active) {
        if (this.tunnel !== undefined || Date.now() >= deadline) throw new Error('Network unavailable');
        this.report(true, '正在获取已授权的设备路由');
        await delay();
        continue;
      }
      const plan = approvedPlan(state);
      if (plan.approval() !== approval) throw new Error('Route approval changed');
      if (this.tunnel === undefined) {
        const fd = await connection.create(interfaceConfig(plan));
        if (this.closed) {
          await connection.destroy();
          return;
        }
        this.tunnel = connection;
        const current = approvedPlan(JSON.parse(mesh.status()) as CoreState);
        if (current.approval() !== approval || !mesh.attach(fd)) throw new Error('Tunnel unavailable');
      }
      if (!mesh.alive()) throw new Error('Packet pump stopped');
      this.report(true, '已连接 · ' + plan.peers.length + ' 台设备 · 收 ' +
        state.rx_packets + ' 包 · 发 ' + state.tx_packets + ' 包 · 丢弃 ' + state.dropped + ' 包');
      await delay();
    }
  }

  private shutdown(message: string): void {
    if (this.closed) return;
    this.closed = true;
    if (this.ownsClient) mesh.stop();
    const tunnel = this.tunnel;
    this.tunnel = undefined;
    if (tunnel !== undefined) {
      tunnel.destroy().catch(() => this.report(false, '请在系统 VPN 设置中确认已断开'));
    }
    this.report(false, message);
  }

  onDestroy(): void {
    this.shutdown('已断开');
  }
}
