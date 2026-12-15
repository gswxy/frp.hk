# 平台与验证矩阵

[English](platforms.md) · [概览](../README.zh-CN.md) · [部署服务端](deploy-server.zh-CN.md) · [移动客户端](mobile.zh-CN.md)

## v0.2.0-alpha.1 构建目标

[打包脚本](../scripts/build-release.sh)覆盖 **20 种操作系统与处理器组合**。每个归档均包含服务端和客户端。存储列指服务端使用的后端。仅凭构建成功，无法确认对应平台的服务启动、流量转发、驱动或 TUN 权限。

| 操作系统 | SQLite | JSON 文件存储 | 运行验证情况 |
| --- | --- | --- | --- |
| Linux | `amd64` | — | 真网检查覆盖 TCP、UDP、HTTP、私密访问、[一次虚拟网络中继传输](mesh.zh-CN.md)和 [Chrome 直连下载](smart-direct.zh-CN.md) |
| Linux | `386`、`armv7`、`arm64`、`riscv64`、`loong64` | `mips`、`mipsle`、`mips64`、`mips64le` | 仅为构建目标 |
| Windows | `amd64`、`386`、`arm64` | — | 仅为构建目标 |
| macOS（`darwin`） | `amd64`、`arm64` | — | 仅为构建目标 |
| FreeBSD | `amd64` | `386`、`arm64` | 仅为构建目标 |
| OpenBSD | `arm64` | `amd64` | 仅为构建目标 |

构建时使用 `CGO_ENABLED=0`。`armv7` 归档使用 `GOARCH=arm GOARM=7`。通过 `-tags frphk_nosqlite` 选择 JSON 后端。升级时请沿用原存储后端，更换二进制文件不会自动转换已有数据库。

- **OpenWrt 和 NAS 设备**需要兼容的 Linux ABI、处理器型号和运行环境。请在实际设备上检查字节序、浮点支持、启动方式、存储与可用内存。打包脚本不生成专用固件包。
- **系统服务**已有 systemd、Windows SCM、launchd 和 BSD rc.d 的相关代码。需要分别在目标系统验证安装、重启、权限、路径和卸载。
- **虚拟网络**依赖可用的 TUN 驱动和网络管理权限。各平台需单独完成[组网测试](mesh.zh-CN.md)。归档中不附带第三方 TUN 驱动。
- **IPv6** 尚无真实网络验证。虚拟网络地址分配器支持 IPv4。[移动客户端](mobile.zh-CN.md)单独构建与验证。Android 测试 APK 不在上述 20 个打包目标之内。

## 复现构建

使用干净的 Linux 源码目录，准备 Go 1.26.4、Make、Bash、tar、gzip、zip 和 sha256sum。仓库中已包含嵌入式控制台。如修改过前端源码，请先使用 Node.js 和 npm 运行 `make console`。打包前使用空的 `dist/` 目录。

```sh
make release VERSION=v0.2.0-alpha.1
(cd dist && sha256sum -c checksums.txt)
```

完整构建生成 `dist/frphk-<os>-<arch>.tar.gz`、额外的 Windows ZIP 包和 `dist/checksums.txt`。若只需单个平台，可用 `TARGET=linux/arm64 COMPILE_ONLY=1 make release VERSION=v0.2.0-alpha.1`，将跳过归档和完整校验清单。本地命令不会发布产物。

## 验证目标平台

1. 记录操作系统、处理器、构建版本和存储后端。启动全新实例，完成初始化并[绑定设备](enroll-devices.zh-CN.md)。
2. 验证双向 TCP 流、UDP 往返、HTTP Host 路由、私密入口和设备撤销。核对文件摘要。重启后检查配置与设备身份是否保留。
3. 分别验证可选的 QUIC、TUN 和[浏览器直连](smart-direct.zh-CN.md)。记录实际路径、回退行为、权限与持续时间。区分本机回环、受控局域网和公网结果。

开发机上可用以下命令测试默认后端、JSON 后端、本地中继与设备直连。可选浏览器测试另有[环境要求](smart-direct.zh-CN.md)。

```sh
go test ./... -count=1 -timeout 180s
go test -tags frphk_nosqlite ./... -count=1 -timeout 180s
go test ./client -run '^TestMeshRelayConcurrentBulk$' -count=1
go test ./internal/punch -run '^TestBulkStreamDirect$' -count=1
```
