# HarmonyOS VPN 接入

[English](README.md) · [移动端架构](../../docs/mobile.zh-CN.md)

**实验性 Stage 模块，面向 API 22 及以上的 arm64-v8a 手机。** 页面提供设备绑定和路由预览，扩展通过 [C 接口](../bridge) 在系统 VPN 和 [Go 中继客户端](../core) 之间传送 IPv4 包。已在 Linux 上验证下文列出的宿主机测试。尚未完成 DevEco 构建、HAP 签名或真机验证。

## 授权和路由

1. 输入控制地址、一次性令牌，以及经可信渠道核对的 64 位十六进制 SHA-256 证书指纹。身份文件位于应用私有目录 `filesDir/frphk`，请排除在备份之外。清除应用数据前，在服务端撤销设备。
2. 在已启用的虚拟网络中加入手机和目标设备。点击「查看设备路由」。此时只建立控制会话，尚未安装系统路由。可选目标限于私有 IPv4 或共享地址空间中的单台设备。忽略网关宣告的局域网路由，不设置默认路由和 DNS。
3. 核对列表，点击「确认路由并请求 VPN 授权」，通过系统授权提示。扩展先保护本进程的网络连接，再连接服务器，并在接入虚拟网卡前复核路由。本机和每个目标均使用 /32。地址、目标列表或 MTU 变化、已建立的连接中断、读写线程异常时，扩展停止 VPN。再次连接前需重新预览授权。
4. 查看收发计数并测试已授权的对端服务。点击「停止 VPN」后核对系统 VPN 状态和原有路由。私有缓存中的状态摘要五秒后过期，只用于展示。

华为的 [VPN 开发指南](https://developer.huawei.com/consumer/cn/doc/harmonyos-guides/net-vpnextension/) 和 [VPN 增强管理 API](https://developer.huawei.com/consumer/cn/doc/harmonyos-references/js-apis-net-vpnextension/) 说明了启动和配置流程。进程网络保护和首次启动时传递 Want 参数需要 API 22。适配层允许 MTU 576 到 1500，最多 1024 条主机路由。初次测试建议采用默认 MTU 1180。

## 接入 DevEco Studio

创建手机端 Native C++ Stage 工程，兼容和目标 SDK 均使用 API 22 或更新版本。保留自己的应用标识和签名材料。在 Linux 构建环境准备 [go.mod](../../go.mod) 指定的 Go、Bash 和带 Clang 的 HarmonyOS Native SDK。

```bash
cd mobile/harmony
export OHOS_NATIVE_HOME=/path/to/ohos/native
./build-core.sh
```

脚本指定 OHOS 的 AArch64 目标与 SDK 系统根目录，检查产物架构和动态依赖。Go 使用 Linux/arm64 后端，在该运行环境仍属实验性。如遇 cgo 或运行时与目标 SDK 不兼容，先解决兼容性问题再打包。不能使用桌面 glibc 或 Android 库替代。

- 将 `main/cpp` 连同生成的头文件复制到 `entry/src/main/cpp`。将 `main/ets/mesh` 和 `main/ets/pages/Mesh.ets` 按原目录结构复制到 `entry/src/main/ets`。将 `libs/arm64-v8a/libfrphk_core.so` 复制到 `entry/libs/arm64-v8a/`。
- 将 [stage-fragments.json5](stage-fragments.json5) 的各段分别合并到 `entry/src/main/module.json5`、`entry/src/main/resources/base/profile/main_pages.json`、`entry/oh-package.json5` 和 `entry/build-profile.json5`。保留已有应用声明。让入口 UIAbility 加载或跳转到 `pages/Mesh`。扩展类型为 `vpn`，保持不对外导出，并为应用声明网络访问权限。
- 通过 ohpm 同步依赖，在 DevEco 构建 entry 模块。检查 HAP 同时包含 `libfrphk.so` 和 `libfrphk_core.so`。可参考华为的 [ABI 指南](https://developer.huawei.com/consumer/en/doc/harmonyos-guides/ohos-abi/) 和 [Node-API 指南](https://developer.huawei.com/consumer/en/doc/harmonyos-guides/napi-guidelines/)。使用自己的开发者账户配置和签名。
- 真机上测试拒绝授权、路由变化、切换网络、撤销设备、停止和重新启动扩展。多次操作后检查文件描述符数量。确认无关目标和控制服务器仍通过原有物理网络访问。

## 宿主机测试

在本目录运行 `./test-host.sh`。需 Bash、Go、g++、带开发头文件的 Node.js 和 TypeScript。可用 `NODE_INCLUDE` 指定 `node_api.h` 所在目录。脚本通过 Node 注册入口加载真实的 Go C 接口和 C++ 插件，用数据报套接字对和模拟对端验证双向读写、停止与重启，并执行纯路由策略测试。运行 `go test -race -tags frphk_mobile ../core`，可使用本地服务端验证固定指纹绑定、两个中继客户端、策略变更和撤销。以上测试未覆盖 ArkUI、系统 VPN 服务或 HarmonyOS 动态库加载。
