# iOS and iPadOS mesh client

[简体中文](README.zh-CN.md) · [Mobile clients](../../docs/mobile.md) · [Mesh setup](../../docs/mesh.md)

**Experimental source for arm64 devices, iOS 16 and later.** The host uses SwiftUI, with English and Simplified Chinese text. An embedded [Packet Tunnel Provider](https://developer.apple.com/documentation/networkextension/nepackettunnelprovider) handles IP packets through Apple's [packet flow](https://developer.apple.com/documentation/networkextension/nepackettunnelflow). The provider uses the [Go mobile core](../core) for pinned enrollment state, mesh membership and relay traffic.

On Linux, Swift 6.1.3 parsed all six Swift files, compiled the shared route policy and ran its checks successfully. The Objective-C bindings were generated and the shell, project specification and entitlement file syntax checked. [Xcode compiled and linked both unsigned targets](https://github.com/gswxy/frp.hk/actions/runs/49436796623) on macOS. Provisioning, signed installation and tunnel behavior on a physical device are still unverified. No signed IPA is provided.

## Check route selection independently

With Swift and Foundation installed, run this from the repository root on Linux or macOS. It checks the CIDR, peer list and packet directions without creating a VPN.

```sh
temp=$(mktemp -d) &&
  swiftc -swift-version 5 mobile/ios/Shared/MeshPolicy.swift mobile/ios/Tests/main.swift \
    -o "$temp/check-routes" &&
  "$temp/check-routes"
```

## Generate and build on macOS

Install Xcode with an iOS SDK, Go 1.26.4 and [XcodeGen](https://github.com/yonaskolb/XcodeGen). Select the intended Xcode with the system developer tools settings. From the repository root, run the following.

```sh
sh mobile/ios/generate.sh
xcodebuild -project mobile/ios/FRPHK.xcodeproj -scheme FRPHK \
  -configuration Debug -destination 'generic/platform=iOS' \
  CODE_SIGNING_ALLOWED=NO build
```

[generate.sh](generate.sh) compiles and executes [route checks](Tests/main.swift) on the Mac. It installs pinned [gomobile and gobind](https://pkg.go.dev/golang.org/x/mobile/cmd/gomobile) tools in a temporary directory, references the checkout from a temporary Go module, builds `Generated/Core.xcframework` for iOS arm64, then generates the native app and extension from [project.yml](project.yml). Go dependencies may require network access. Regenerate after changes to the project or shared core. The unsigned build only checks compilation and linking.

## Sign and install

1. Open `mobile/ios/FRPHK.xcodeproj`. Set the project-level `FRPHK_APP_ID` to your own registered identifier. The extension uses the same identifier plus `.Tunnel`. Use your development team for both targets.
2. Register an [App Group](https://developer.apple.com/documentation/xcode/configuring-app-groups) named `group.<your-app-id>`. Enable this group and **Network Extensions → Packet Tunnel** on both targets and their provisioning profiles. Check the resolved values in [Network.entitlements](Network.entitlements). Keep team IDs, profiles and signing keys outside Git.
3. Build and run the `FRPHK` scheme on an authorized iPhone or iPad. Use the system permission prompts. The app creates its own VPN profile with [NETunnelProviderManager](https://developer.apple.com/documentation/networkextension/netunnelprovidermanager) and leaves other profiles alone.

## Connect a test device

1. Start a matching server. Obtain a fresh enrollment token and independently check the 64-character SHA-256 fingerprint. Enter the control server's numeric IPv4 address and TCP port, device name, fingerprint and token. The current adapter requires a numeric control endpoint.
2. Select **Enroll device**. The token is cleared from the form and stays out of the VPN profile. The app and extension share a protected state directory excluded from backup. Protect the device as you would a private key.
3. In the server console, enable the virtual network and add this device and at least one other peer. Use an isolated test network. Enter its exact, canonical IPv4 prefix on the device, for example `100.78.0.0/16`. Confirm that it does not overlap local services.
4. Tap **Connect**, approve the system VPN request, then check the assigned address and peer count. Transfer a non-sensitive file to a peer and compare digests at both ends. Verify other destinations and DNS remain unaffected. Use **Refresh** to inspect drop counters, then **Disconnect** to release the tunnel.

## Routing and lifecycle limits

- The approved CIDR constrains the membership list. Every installed route is a single peer `/32`. The adapter accepts 1–1,024 distinct peers. The interface itself uses a host mask. The provider rejects default routes, advertised LAN prefixes, invalid peers, the server address and mismatched network settings. Only private IPv4 or `100.64.0.0/10` space is eligible.
- The provider leaves DNS, IPv6, proxy and default-route settings untouched. This prototype carries mesh relay traffic only. It does not publish local services or act as a gateway.
- Startup has a 20-second deadline. A lost session or a change in the address, peer list or MTU stops the tunnel. Review the configuration and reconnect explicitly. Keep the phone unlocked for first setup.
- To retire a test device, disconnect, revoke the identity on the server, remove the FRP.HK VPN profile in system settings and delete the app. Check that the old identity cannot reconnect. Verify sleep, network transitions, battery consumption and memory pressure on target hardware before relying on the client.
