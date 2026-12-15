# 实验性移动客户端

[English](mobile.md) · [平台矩阵](platforms.zh-CN.md) · [虚拟网络指南](mesh.zh-CN.md)

移动客户端通过服务端中继加入私有 IPv4 虚拟网络。手机需要独立的设备身份和操作系统的 VPN 授权。访问[智能直连网站](smart-direct.zh-CN.md)的普通访客无需安装移动客户端。

## 平台进度

| 平台 | 实现 | 验证边界 |
| --- | --- | --- |
| [Android](../mobile/android) | Java 应用、`VpnService` 和连接 Go 的 JNI 桥接层 | ARM64 与 x86_64 APK 已用本地测试密钥签名并[发布](https://github.com/gswxy/frp.hk/releases/tag/v0.2.0-alpha.1)。[Android 15 x86_64 模拟器](https://github.com/gswxy/frp.hk/actions/runs/49437360988)已安装 CI 构建并打开绑定页面。真机 VPN 待验证 |
| [iOS 与 iPadOS](../mobile/ios/README.zh-CN.md) | SwiftUI 主应用与 Packet Tunnel 扩展，脚本生成 Xcode 工程 | Linux 已生成 Objective-C 绑定，使用 Swift 6.1.3 编译并通过路由测试。[Xcode 已构建未签名的主应用和扩展](https://github.com/gswxy/frp.hk/actions/runs/49436796623)。签名和真机运行仍待验证 |
| [HarmonyOS](../mobile/harmony) | Stage 工程源码、ArkTS VPN 扩展与原生桥接层 | 桥接层、双向包转发和路由策略已通过 Linux 宿主机测试。SDK 构建、签名与设备验证待完成 |

移动客户端独立于桌面系统归档。请使用测试设备和非敏感流量。此 Alpha 版本尚未在应用商店分发。

## 共享核心的职责

[Go 共享核心](../mobile/core)使用一次性令牌和固定的控制证书指纹进行绑定，加载本地设备身份并运行已认证的会话。它通过有界数据包接口与原生适配层通信。操作系统创建 VPN 接口，控制权限、接口生命周期和路由。

- 移动客户端可通过中继与获授权的成员交换 IPv4 数据包，不发布公网应用，也不作为子网网关。当前移动端路径不提供设备间直连。
- 路由列表中每个对端均使用私有 IPv4 或运营商级 NAT 地址，掩码为 `/32`。虚拟网络 CIDR 用来确定成员范围，不会作为整段路由安装。此路径不接管默认路由和 DNS，也不接入 IPv6 或已宣告的局域网。
- 核心核对方向、成员身份、数据包长度与 MTU，拒绝 IPv4 分片和 IP 选项。两个方向各有 128 个数据包的队列。高负载时可能丢包，测试时请核对流量与丢包计数。
- 证书指纹、私钥和设备缓存都需要保护，请保存在应用私有存储中。设备遗失后应从服务端撤销。中继能够读取未加密的应用数据。

## 试用 Android 构建

[构建脚本](../mobile/android/build.sh)面向 Linux x86-64 主机，需要 Go、JDK、zip、Android SDK 与 NDK。将 `ANDROID_NDK_HOME` 指向 NDK 根目录，`ANDROID_JAR` 指向 SDK 平台的 `android.jar`，`BUILD_TOOLS` 指向 SDK 构建工具目录。清单要求最低 API 级别为 28。在仓库根目录执行下列命令。

```sh
ABI=arm64-v8a bash mobile/android/build.sh
ABI=x86_64 bash mobile/android/build.sh
```

安装时请使用自己的测试签名环境，将密钥库和密码保存在仓库之外。先用设备原有网络连接，填写服务端地址、已核实的 SHA-256 指纹和一次性令牌。绑定设备，在服务端控制台将它与至少一台对端加入虚拟网络。连接后检查下发的地址，仅确认预期路由，再授予系统 VPN 权限。修改路由或身份前先断开连接。

iOS 请参照独立的[工程生成与签名指南](../mobile/ios/README.zh-CN.md)，填写完整的授权网段与数字 IPv4 控制地址。

## 分层验证

开发主机可先运行共享核心测试。集成测试使用本地服务端与两个数据包适配器检查绑定、中继、ACL 和撤销流程。该测试不会启动手机系统的 VPN。

```sh
go test ./mobile/core -count=1 -timeout 90s
go test ./mobile/core -run '^TestMobileMeshRelay$' -count=1 -timeout 90s
```

每次真机试验请记录系统版本、ABI、构建和路由范围，移除私有地址与标识。依赖客户端前请完成下列检查。

1. 使用已核实的指纹绑定，测试错误指纹、过期凭证、断网和已撤销身份。
2. 在两端比对文件 SHA-256，验证成员间传输。分别检查被拒绝的目标、无关公网流量和 DNS。
3. 变更成员、切换 Wi-Fi 与蜂窝网络、锁屏再恢复。检查过期路由是否消失，以及用户能否恢复连接。
4. 测量耗电、内存、丢包与连接时长。确认停止后 VPN 路由已移除，并能完整停用设备。
