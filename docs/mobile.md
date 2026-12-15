# Experimental mobile clients

[简体中文](mobile.zh-CN.md) · [Platform matrix](platforms.md) · [Mesh guide](mesh.md)

The mobile client joins a private IPv4 mesh over the server relay. The phone needs its own enrolled identity and operating-system VPN consent. Ordinary visitors to a [smart-direct website](smart-direct.md) do not need a mobile client.

## Platform status

| Platform | Implementation | Verification boundary |
| --- | --- | --- |
| [Android](../mobile/android) | Java app, `VpnService` and a JNI bridge to Go | ARM64 and x86_64 test APKs were signed with a local key and [published](https://github.com/gswxy/frp.hk/releases/tag/v0.2.0-alpha.1). [Android 15 x86_64 emulator](https://github.com/gswxy/frp.hk/actions/runs/49437360988) installed the CI build and opened enrollment. Device VPN tests pending |
| [iOS and iPadOS](../mobile/ios/README.md) | SwiftUI app and Packet Tunnel extension, generated Xcode project | Objective-C bindings generated on Linux. Swift 6.1.3 compiled and passed the route tests. [Unsigned app and extension built with Xcode](https://github.com/gswxy/frp.hk/actions/runs/49436796623). Signing and physical-device operation remain unverified |
| [HarmonyOS](../mobile/harmony) | Stage project sources, ArkTS VPN extension and native bridge | Linux host tests passed for the bridge, packet pump and route policy. SDK build, signing and device tests pending |

These clients are separate from desktop release archives. Use test devices and non-sensitive traffic. This alpha has no store distribution.

## What the core does

The [shared Go engine](../mobile/core) enrolls with a one-time token and a pinned control certificate, loads a local device identity and runs the authenticated session. It exposes a bounded packet interface to the native adapter. The native OS creates the VPN interface and controls permission, interface lifetime and routes.

- A mobile client can exchange IPv4 packets with authorized mesh peers over the relay. It publishes no public app or subnet gateway. The mobile path does not provide direct peer transport.
- The route list contains individual private IPv4 or carrier-grade NAT peer addresses, each with a `/32` mask. A virtual-network CIDR describes membership. It is never the route installed for an entire subnet. Default routes, DNS takeover, IPv6 and LAN advertisements are outside this path.
- The core checks direction, membership, packet length and MTU, and rejects IPv4 fragments and IP options. Each direction has a queue of 128 packets. Under pressure, packets may be dropped. Inspect traffic and drop counts when testing.
- The certificate pin, key and cached device state remain sensitive. Keep them in private application storage. Revoke lost devices from the server. The relay can see unencrypted application data.

## Try an Android build

The [build script](../mobile/android/build.sh) targets a Linux x86-64 host with Go, a JDK, zip and the Android SDK and NDK. Set `ANDROID_NDK_HOME` to the NDK root, `ANDROID_JAR` to the SDK platform's `android.jar` and `BUILD_TOOLS` to the SDK build-tools directory. The manifest sets a minimum API level of 28. From the repository root, run the following.

```sh
ABI=arm64-v8a bash mobile/android/build.sh
ABI=x86_64 bash mobile/android/build.sh
```

Use your own test signing environment for installation. Keep the keystore and passwords outside this repository. Start with the device's standard network connection. Enter the server endpoint, verified SHA-256 fingerprint and one-time token. Enroll the device and add it to the mesh in the server console alongside a peer. Connect, review the offered addresses, approve only the intended routes, then grant the system VPN permission. Stop the connection before changing routes or identity.

For iOS, follow the separate [generation and signing instructions](../mobile/ios/README.md). Enter the exact approved network and a numeric IPv4 control endpoint.

## Verify in layers

Run the shared-core tests on a development host. The integration case uses a local server and two packet adapters to exercise enrollment, relay, ACLs and revocation. This does not start a mobile OS VPN.

```sh
go test ./mobile/core -count=1 -timeout 90s
go test ./mobile/core -run '^TestMobileMeshRelay$' -count=1 -timeout 90s
```

For each physical-device trial, record the OS and ABI, build and route set without private addresses or identifiers. Check the following before relying on a client.

1. Enroll with a verified pin. Test a wrong pin, expired token, loss of connectivity and revoked identity.
2. Verify a peer transfer by comparing SHA-256 at both ends. Test a blocked destination, unrelated Internet traffic and DNS separately.
3. Change membership, switch between Wi-Fi and cellular, lock the screen and resume. Verify that outdated routes disappear and that the user can recover.
4. Measure battery use, memory, drop counts and connection lifetime. Confirm that stopping removes the VPN's routes and that the device can be retired cleanly.
