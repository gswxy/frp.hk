import { common, Want } from '@kit.AbilityKit';
import { vpnExtension } from '@kit.NetworkKit';
import mesh from 'libfrphk.so';
import { approvedPlan, CoreState } from '../mesh/Policy';
import { latest } from '../mesh/Activity';

@Entry
@Component
struct Mesh {
  @State private server: string = '';
  @State private pin: string = '';
  @State private token: string = '';
  @State private message: string = '请绑定设备，已绑定可直接查看路由';
  @State private approval: string = '';
  @State private routes: string = '';
  @State private busy: boolean = false;
  @State private active: boolean = false;
  private preview: boolean = false;
  private deadline: number = 0;
  private timer: number = -1;

  private host(): common.UIAbilityContext {
    return this.getUIContext().getHostContext() as common.UIAbilityContext;
  }

  private intent(): Want {
    return { bundleName: this.host().applicationInfo.name, abilityName: 'MeshVpnAbility' };
  }

  aboutToAppear(): void {
    this.tick();
    this.timer = setInterval(() => this.tick(), 1000);
  }

  aboutToDisappear(): void {
    clearInterval(this.timer);
    this.token = '';
    this.cancelPreview();
  }

  private async enroll(): Promise<void> {
    const token = this.token.trim();
    this.token = '';
    this.approval = '';
    this.routes = '';
    this.busy = true;
    try {
      const ok = await mesh.enroll(this.host().filesDir, this.server.trim(), token,
        this.pin.trim(), 'HarmonyOS');
      this.message = ok ? '已绑定，请将设备加入虚拟网络' : '绑定失败，请核对服务器、指纹及令牌';
    } catch {
      this.message = '绑定失败';
    } finally {
      this.busy = false;
    }
  }

  private cancelPreview(): void {
    if (this.preview) mesh.stop();
    this.preview = false;
    this.busy = false;
  }

  private requestPreview(): void {
    this.approval = '';
    this.routes = '';
    this.preview = mesh.start(this.host().filesDir);
    this.busy = this.preview;
    this.deadline = Date.now() + 30000;
    this.message = this.preview ? '正在读取设备列表，尚未启用 VPN' : '请检查是否已绑定或已有会话';
  }

  private tick(): void {
    if (this.preview) {
      try {
        const state = JSON.parse(mesh.status()) as CoreState;
        if (state.running && (!state.connected || !state.mesh_active) && Date.now() < this.deadline) return;
        const plan = approvedPlan(state);
        this.approval = plan.approval();
        this.routes = plan.peers.map((ip: string) => ip + '/32').join('、');
        this.message = '本机 ' + plan.local + '，仅下列目标通过 VPN';
      } catch {
        this.message = '请确认网络已启用、有其他成员且 MTU 不超过 1500';
      }
      this.cancelPreview();
      return;
    }
    if (this.busy) return;
    const info = latest(this.host().cacheDir);
    if (info !== undefined && (info.active || this.active)) {
      this.active = info.active;
      this.message = info.message;
    } else if (this.active && Date.now() > this.deadline) {
      this.message = '连接状态已过期，请停止并检查系统 VPN 设置';
    }
  }

  private async connect(): Promise<void> {
    if (!this.approval) return;
    const want = this.intent();
    want.parameters = { approvedRoutes: this.approval };
    this.approval = '';
    this.busy = true;
    this.message = '请在系统提示中确认授权';
    try {
      await vpnExtension.startVpnExtensionAbility(want);
      this.active = true;
      this.deadline = Date.now() + 10000;
      this.message = '等待 VPN 创建完成';
    } catch {
      this.message = '授权已取消或扩展无法启动';
    } finally {
      this.busy = false;
    }
  }

  private async disconnect(): Promise<void> {
    this.busy = true;
    try {
      await vpnExtension.stopVpnExtensionAbility(this.intent());
      this.message = '已请求停止 VPN';
      this.active = false;
    } catch {
      this.message = '请在系统 VPN 设置中确认已断开';
    } finally {
      this.busy = false;
    }
  }

  build() {
    Scroll() {
      Column({ space: 14 }) {
        Text('FRP.HK · 私有网络').fontSize(26).fontWeight(FontWeight.Bold)
        Text('请先通过可信渠道核对服务器的 SHA-256 指纹。仅连接自己管理的设备。').fontSize(14)
        TextInput({ placeholder: '服务器 host:port', text: this.server })
          .onChange((value: string) => this.server = value)
        TextInput({ placeholder: '已核验的证书指纹（64 位十六进制）', text: this.pin })
          .onChange((value: string) => this.pin = value)
        TextInput({ placeholder: '一次性绑定令牌', text: this.token }).type(InputType.Password)
          .onChange((value: string) => this.token = value)
        Button('绑定设备').enabled(!this.busy && !this.active && this.pin.length === 64 && this.token.length > 0)
          .onClick(() => this.enroll())
        Button('查看设备路由').enabled(!this.busy && !this.active).onClick(() => this.requestPreview())
        Text(this.message).fontSize(16)
        if (this.routes.length > 0) {
          Text(this.routes).fontSize(14)
        }
        Button('确认路由并请求 VPN 授权').enabled(!this.busy && !this.active && this.approval.length > 0)
          .onClick(() => this.connect())
        Button('停止 VPN').enabled(!this.busy).onClick(() => this.disconnect())
      }.width('100%').padding(24)
    }
  }
}
