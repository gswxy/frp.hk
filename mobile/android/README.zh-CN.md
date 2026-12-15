# Android 组网测试客户端

[English](README.md) · [移动端设计](../../docs/mobile.zh-CN.md)

要求 Android 9 或更高版本、一次性绑定码和通过可信渠道核实的服务器证书指纹。管理员需要把设备加入组网。客户端只添加列表中的单个 IPv4 地址，并把本应用排除在 VPN 之外。手机不能发布本地服务、充当子网网关或修改默认路由。

## 在仓库根目录构建

准备 Linux x86-64、JDK 17、go.mod 指定版本的 Go、zip、Android SDK 平台 35、构建工具 35 和 NDK r27c。脚本输出未签名的 APK。请使用独立的本地签名密钥，并将其保存在仓库之外。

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

模拟器需单独签名 amd64 产物。使用本地测试密钥签名的 APK 仅供测试设备试用。

## 连接

1. 填入服务器地址与控制端口、已核对的指纹和一次性绑定码，点选「绑定这台设备」。提交后绑定码输入框会清空。
2. 在服务端控制台把手机和一个对端加入同一组网。点选「获取设备列表」，逐个核对地址，仅在信任该网络时同意系统 VPN 授权。
3. 访问对端已授权的服务，并检查双向包数。撤销授权或路由变更会停止服务，重连前请重新核对列表。
4. 点选「断开连接」。清除应用数据或卸载前，先在服务器撤销该设备。

设备密钥和配置存放在禁止备份的应用私有目录，硬件密钥保护和实体手机运行仍待验证。参考 [Android VPN 指南](https://developer.android.com/develop/connectivity/vpn)。
