# HarmonyOS VPN integration

[简体中文](README.zh-CN.md) · [Mobile architecture](../../docs/mobile.md)

**Experimental Stage module, arm64-v8a, API 22 or later.** The page enrolls a device and previews individual peer addresses. The extension forwards IPv4 packets between a system VPN and the [Go relay client](../core) through [its C ABI](../bridge). The host checks below run on Linux. A signed HAP, DevEco build and physical device verification are outstanding.

## Consent and routes

1. Enroll from the page using the server control address, a one-time token, and the 64-digit SHA-256 certificate fingerprint verified through another trusted channel. The app stores its identity under `filesDir/frphk`. Keep the directory private and out of backups. Use server-side revocation before clearing application data.
2. Add the device and its peers to an enabled mesh. Choose **查看设备路由** to review the addresses. The preview opens the control session without installing OS routes. The UI shows only individual private or shared-address IPv4 hosts. No LAN advertisements, default route or DNS changes are accepted.
3. Confirm the list and approve the OS VPN prompt. The extension protects its process before dialing the server. It rechecks the approved plan before attaching the interface. The local address and each peer use prefix length 32. A changed address, peer list or MTU, a lost live session or a failed packet worker stops the tunnel. Review and approve again to reconnect.
4. Check the packet counts and test one authorized peer service. Use **停止 VPN** and verify the OS VPN status and original routing. The display snapshot in the private cache expires after five seconds and cannot authorize a session.

Huawei documents [the VPN workflow](https://developer.huawei.com/consumer/en/doc/HarmonyOS-Guides/net-vpnextension/) and [Network Kit VPN APIs](https://developer.huawei.com/consumer/en/doc/harmonyos-references/js-apis-net-vpnextension/). API 22 provides process protection and first-launch Want parameters. The adapter requires an MTU from 576 through 1500 and caps the approved set at 1024 host routes. Keep the default mesh MTU of 1180 for initial trials.

## Integrate with DevEco Studio

Create a Native C++ Stage phone project. Select a compatible and target SDK of API 22 or newer. Keep its own application identifiers and signing material. Use a Linux development environment with the Go version in [go.mod](../../go.mod), Bash, the HarmonyOS Native SDK and its Clang toolchain.

```bash
cd mobile/harmony
export OHOS_NATIVE_HOME=/path/to/ohos/native
./build-core.sh
```

The script targets the SDK sysroot with an AArch64 OHOS compiler and checks the ELF architecture and runtime dependencies. Go uses its Linux/arm64 backend, which is experimental on this runtime. If cgo or the runtime needs adaptation to your SDK, stop and resolve that compatibility issue before packaging. Do not substitute a glibc or Android library.

- Copy `main/cpp` to `entry/src/main/cpp` including the generated header. Copy `main/ets/mesh` and `main/ets/pages/Mesh.ets` into `entry/src/main/ets`, preserving subdirectories. Copy `libs/arm64-v8a/libfrphk_core.so` to `entry/libs/arm64-v8a/`.
- Merge the sections of [stage-fragments.json5](stage-fragments.json5) into `entry/src/main/module.json5`, `entry/src/main/resources/base/profile/main_pages.json`, `entry/oh-package.json5` and `entry/build-profile.json5`. Keep existing app declarations. Load `pages/Mesh` in the entry UIAbility or navigate there. Set the extension type to `vpn`, keep it unexported and grant the application internet access.
- Sync dependencies with ohpm, build the entry module with DevEco and inspect the HAP for both `libfrphk.so` and `libfrphk_core.so`. The [ABI settings](https://developer.huawei.com/consumer/en/doc/harmonyos-guides/ohos-abi/) and [Node-API guidance](https://developer.huawei.com/consumer/en/doc/harmonyos-guides/napi-guidelines/) cover the native layer. Provision and sign in your development account.
- On a phone test authorization cancellation, route change, network handoff, revocation, extension shutdown and restart. Inspect descriptor counts after repeated cycles. Verify that traffic to unrelated destinations and the server still uses the original physical network.

## Host checks

Run `./test-host.sh` here with Bash, Go, g++, Node.js with headers and TypeScript. If necessary set `NODE_INCLUDE` to the directory containing `node_api.h`. It compiles the actual Go C ABI and C++ addon using the Node registration shim, tests packet workers with datagram socket pairs and a simulated peer, and executes the pure route policy. Run `go test -race -tags frphk_mobile ../core` to exercise pinned enrollment, two real relay clients, policy changes and revocation against a local server. These checks omit ArkUI, the OS VPN service and the HarmonyOS loader.
