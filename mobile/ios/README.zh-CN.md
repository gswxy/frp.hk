# iOS 与 iPadOS 虚拟网络客户端

[English](README.md) · [移动客户端](../../docs/mobile.zh-CN.md) · [虚拟网络设置](../../docs/mesh.zh-CN.md)

**面向 iOS 16 及以上 arm64 真机的实验性源码。** 主应用使用 SwiftUI，提供简体中文与英文界面。内嵌的 [Packet Tunnel Provider](https://developer.apple.com/documentation/networkextension/nepackettunnelprovider) 通过 Apple 的[数据包接口](https://developer.apple.com/documentation/networkextension/nepackettunnelflow)收发 IP 数据包。扩展使用 [Go 移动核心](../core)读取已固定指纹的绑定状态，处理虚拟网络成员与中继流量。

在 Linux 上，Swift 6.1.3 已解析全部 6 个 Swift 文件，编译共享路由策略并成功运行其测试。另已生成 Objective-C 绑定，检查 Shell、工程描述和权限文件语法。[macOS 上的 Xcode 构建](https://github.com/gswxy/frp.hk/actions/runs/49436796623)已编译并链接未签名的主应用和扩展。开发者权限、签名安装和真机隧道行为仍待验证。当前不提供已签名的 IPA。

## 单独检查路由选择

安装 Swift 与 Foundation 后，可在 Linux 或 macOS 的仓库根目录执行下列命令。该测试核对网段、对端列表和数据包方向，无需创建 VPN。

```sh
temp=$(mktemp -d) &&
  swiftc -swift-version 5 mobile/ios/Shared/MeshPolicy.swift mobile/ios/Tests/main.swift \
    -o "$temp/check-routes" &&
  "$temp/check-routes"
```

## 在 macOS 上生成并构建工程

安装包含 iOS SDK 的 Xcode、Go 1.26.4 和 [XcodeGen](https://github.com/yonaskolb/XcodeGen)。在系统开发者工具设置中选择所需的 Xcode。从仓库根目录运行下列命令。

```sh
sh mobile/ios/generate.sh
xcodebuild -project mobile/ios/FRPHK.xcodeproj -scheme FRPHK \
  -configuration Debug -destination 'generic/platform=iOS' \
  CODE_SIGNING_ALLOWED=NO build
```

[generate.sh](generate.sh) 在 Mac 上编译并运行[路由检查](Tests/main.swift)，将固定版本的 [gomobile 与 gobind](https://pkg.go.dev/golang.org/x/mobile/cmd/gomobile) 安装到临时目录，在临时 Go 模块中引用当前源码，生成适用于 iOS arm64 的 `Generated/Core.xcframework`，然后根据 [project.yml](project.yml) 生成原生应用和扩展工程。获取 Go 依赖可能需要联网。工程或共享核心变更后请重新生成。未签名构建仅检查编译与链接。

## 签名与安装

1. 打开 `mobile/ios/FRPHK.xcodeproj`。将工程级 `FRPHK_APP_ID` 改为已登记的应用标识，扩展在其后添加 `.Tunnel`。两个目标均使用自己的同一开发团队。
2. 注册名为 `group.<your-app-id>` 的[应用组](https://developer.apple.com/documentation/xcode/configuring-app-groups)。为两个目标及其描述文件都启用该应用组和 **Network Extensions → Packet Tunnel**。在 [Network.entitlements](Network.entitlements) 中核对展开后的值。团队标识、描述文件和签名密钥均不应进入 Git。
3. 在获授权的 iPhone 或 iPad 上构建并运行 `FRPHK` 方案，按系统提示授予权限。应用使用 [NETunnelProviderManager](https://developer.apple.com/documentation/networkextension/netunnelprovidermanager) 创建自己的 VPN 配置，保留其他配置。

## 连接测试设备

1. 启动版本配套的服务端。申请新的绑定凭证，独立核对 64 位十六进制 SHA-256 指纹。输入控制服务器的 IPv4 地址与 TCP 端口、设备名称、指纹和凭证。当前适配层要求用数字 IP 指定控制地址。
2. 点击「绑定设备」。凭证将从表单清除，也不会写入 VPN 配置。应用与扩展共用受保护且排除在备份之外的状态目录。请像保管私钥一样保护设备。
3. 在服务端控制台启用虚拟网络，加入本设备以及至少一台对端。建议使用隔离的测试网络。在手机上准确填写该网络的规范 IPv4 前缀，如 `100.78.0.0/16`。确认与本地服务没有冲突。
4. 点击「连接」，同意系统 VPN 请求，检查分配的地址与对端数。向对端传输非敏感文件并核对两端摘要。确认其他目标与 DNS 未受影响。按「刷新」查看丢包计数，再点击「断开」释放隧道。

## 路由与生命周期限制

- 授权 CIDR 用于限制成员范围。每条系统路由只指向单台对端的 `/32` 地址。适配层接受 1–1,024 台不同的对端，接口本身也使用主机掩码。扩展拒绝默认路由、宣告的局域网前缀、无效成员、服务器地址和不匹配的网络设置。仅允许私有 IPv4 或 `100.64.0.0/10` 地址空间。
- 扩展保留原有 DNS、IPv6、代理和默认路由设置。此原型仅承载虚拟网络中继流量，不发布本机服务，也不提供网关。
- 启动期限为 20 秒。会话断开，或者地址、成员列表、MTU 发生变化时，隧道会停止。请核对配置后手动重连。首次设置时保持设备解锁。
- 停用测试设备时，先断开连接并在服务端撤销身份，再通过系统设置移除 FRP.HK 的 VPN 配置并删除应用。确认原身份无法重连。依赖该客户端前，请在目标硬件验证睡眠、网络切换、耗电和内存压力。
