# Android mesh test client

[简体中文](README.zh-CN.md) · [Mobile design](../../docs/mobile.md)

This is a mesh-only client. It requires Android 9 or newer, an enrollment code, a server certificate fingerprint confirmed through a trusted channel and an administrator who can assign mesh membership. The client installs only the listed IPv4 host routes and excludes its own package from the VPN. Service publishing, subnet gateways and a default route are disabled.

## Build from the repository root

Use Linux x86-64, JDK 17, Go from go.mod, zip, Android SDK platform 35, build tools 35 and NDK r27c. The script creates an unsigned APK. Choose a separate local signing key and keep it outside the repository.

```sh
export ANDROID_NDK_HOME="$ANDROID_HOME/ndk/27.2.12479018"
export ANDROID_JAR="$ANDROID_HOME/platforms/android-35/android.jar"
export BUILD_TOOLS="$ANDROID_HOME/build-tools/35.0.0"
mobile/android/build.sh
ABI=x86_64 mobile/android/build.sh
"$BUILD_TOOLS/apksigner" sign --ks "$HOME/mesh-test.p12" \
  --out dist/mobile/mesh-test.apk dist/mobile/frphk-android-arm64-unsigned.apk
"$BUILD_TOOLS/apksigner" verify --verbose dist/mobile/mesh-test.apk
```

For the emulator, sign the amd64 output separately. An APK signed with a local test key is for test devices only.

## Connect

1. Enter the server host and control port, verified fingerprint and one-time code. Choose **Enroll this device**. The token field is cleared after submission.
2. Add this device and a peer to the same mesh from the server console. Choose **Get peer list**. Verify each address and accept the VPN prompt only for a trusted mesh.
3. Connect to an authorized service on a listed peer. Check both packet counters. The service stops on withdrawal of consent or a route change. Recheck the list before reconnecting.
4. Choose **Disconnect**. Revoke the device from the server before clearing app storage or uninstalling.

The device key and configuration are stored in the private, non-backed-up app directory. Hardware-backed key storage and operation on physical phones remain unverified. See the [Android VPN guide](https://developer.android.com/develop/connectivity/vpn).
