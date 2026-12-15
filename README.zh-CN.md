# FRP.HK · Hybrid Kernel 混合连接内核

**源于穿透，不止于穿透。** 新一代自托管网络引擎。

[English](README.md) · [官网](https://frp.hk) · [GitHub Releases](https://github.com/gswxy/frp.hk/releases) · [更新日志](CHANGELOG.zh-CN.md)

部署一台服务端，在每台绑定设备上运行一个后台客户端。你可以通过内置控制台发布应用、授权另一台设备私密访问，也可以把多台设备加入虚拟网络。混合连接内核可以协商设备间直连，也可以通过你的服务器中继流量。

**v0.2.0-alpha.1** 供测试使用。关键业务请继续使用已经验证的链路。FRP.HK 是独立的 Apache-2.0 项目，与 [frp](https://github.com/fatedier/frp) 官方无关联，两者的协议和配置格式互不兼容。

## 按用途选择连接方式

| 用途 | 实现方式 | 验证范围与限制 |
| --- | --- | --- |
| 发布公网应用 | 转发 TCP、UDP 端口，或按域名路由 HTTP | 已通过自动化端到端测试和 Linux 真网检查 |
| 提供 HTTPS | 配置自己的证书或启用 ACME。独立端口透传用 `tls` | 已实现。公信证书的签发与续期需要在实际站点验证 |
| 私密访问 TCP 服务 | 为另一台已绑定设备分配 STCP 入口 | 已测试中继和半关闭。QUIC 直连受网络条件影响 |
| 多台设备组网 | TUN 接口、IPv4 地址、设备间链路、子网路由与 ACL | 实验性功能。一次跨网 Linux TUN 中继传输 18 MiB，SHA-256 一致 |
| 分担网站下载流量 | 首屏加载后，智能直连尝试建立浏览器到设备的 WebRTC 数据通道 | 实验性功能，默认关闭。Chrome 已验证直连下载、范围请求和 HTTP 回退。访客可能获知源站 IP |
| 手机加入虚拟网络 | 实验性中继组网，仅按 IPv4 对端添加主机路由 | Android 已构建测试 APK。iOS 与 HarmonyOS 仍需原生平台验证 |

构建状态见[平台矩阵](docs/platforms.zh-CN.md)。IPv6 尚未在真实网络中验证。

## 试用一个 HTTP 应用

示例使用一台 Linux 服务器和一台待绑定设备。设备只需能访问控制端口。控制台和演示用的 HTTP 入口都只监听服务器本机。

### 1. 准备两个二进制文件

从 [v0.2.0-alpha.1](https://github.com/gswxy/frp.hk/releases/tag/v0.2.0-alpha.1) 下载配套的服务端和客户端。也可以在源码目录里用 Go 1.26.4 和 Make 构建。构建时会嵌入仓库中已有的控制台。

```sh
make build VERSION=v0.2.0-alpha.1
go test ./... -count=1 -timeout 180s
```

### 2. 启动服务端

分别在两台机器上选择**仓库之外**的新工作目录，将对应的二进制文件放入其中的 `bin/`，避免将生成的密钥写进仓库。在服务器上首次执行以下命令，并保持服务端运行。以后启动只需执行最后一行。

```sh
umask 077
mkdir -p demo-server
cat > demo-server/server.toml <<'TOML'
[server]
bind = "0.0.0.0:7000"
web_bind = "127.0.0.1:7400"
vhost_http_bind = "127.0.0.1:8088"
data_dir = "./demo-server/data"
punch_port = 0
TOML
./bin/frphk-server run --config ./demo-server/server.toml
```

在服务器本机打开[控制台](http://127.0.0.1:7400/)。如果服务器在远端，先在操作电脑上运行以下命令并保持隧道连接。

```sh
ssh -N -L 7400:127.0.0.1:7400 -L 8088:127.0.0.1:8088 admin@server.example.com
```

输入服务端日志里的安装码，设置管理员密码。点击「添加设备」，在 15 分钟内使用一次性凭证并核对证书指纹。

### 3. 绑定并运行设备

在目标设备上替换服务器域名和引号里的两个占位符。使用新的状态目录，并限制该目录的访问权限。

```sh
./bin/frphk-client enroll --server server.example.com:7000 \
  --token '<one-time-token>' --fingerprint '<sha256-fingerprint>' \
  --name demo-device --state-dir "$PWD/demo-device"
./bin/frphk-client run --config "$PWD/demo-device/client.toml"
```

### 4. 验证路由

选择「新建应用」→ 目标设备 →「网页服务」。将本地地址设为设备上正在运行的 HTTP 服务，例如 `127.0.0.1:8080`。自定义域名填写 `demo.example.com`。在操作电脑上通过隧道测试，无需修改 DNS。

```sh
curl --fail --show-error -H 'Host: demo.example.com' http://127.0.0.1:8088/
```

应当收到源站响应。服务端按 Host 请求头选择应用。如需对外发布，参见[部署指南](docs/deploy-server.zh-CN.md)。

## 使用指南

- [部署与备份服务端](docs/deploy-server.zh-CN.md) · [绑定或更换设备](docs/enroll-devices.zh-CN.md)
- [发布应用](docs/publish-apps.zh-CN.md) · [配置私密访问](docs/private-access.zh-CN.md)
- [搭建虚拟网络](docs/mesh.zh-CN.md) · [测试智能直连](docs/smart-direct.zh-CN.md)
- [安全模型](docs/security.zh-CN.md) · [平台矩阵](docs/platforms.zh-CN.md) · [移动客户端](docs/mobile.zh-CN.md)
- [与 frp 的兼容性](docs/frp-compat.zh-CN.md) · [基准测试方法](bench/README.zh-CN.md)

[Apache-2.0 许可证](LICENSE) · [第三方声明](NOTICE) · [报告安全问题](SECURITY.md)
