# 在 Linux 上部署服务端

[English](deploy-server.md) · [概览](../README.zh-CN.md) · [安全模型](security.zh-CN.md)

选择自己管理且有空闲 TCP 控制端口的主机。临时前台测试可用[快速开始](../README.zh-CN.md)。下面以独立的 systemd 主机和 Linux amd64 压缩包为例，请按主机架构调整文件名。

## 安装与初始化

使用 [GitHub Releases](https://github.com/gswxy/frp.hk/releases) 时，从同一版本获取压缩包与 `checksums.txt`。确认对应文件校验通过后再解压。

```sh
grep ' frphk-linux-amd64.tar.gz$' checksums.txt | sha256sum -c - &&
  tar -xzf frphk-linux-amd64.tar.gz &&
  sudo install -m 0755 frphk-linux-amd64/frphk-server /usr/local/bin/frphk-server
```

从源码构建时，执行 `make build VERSION=v0.2.0-alpha.1`，改为安装 `bin/frphk-server`。创建 `/etc/frphk/server.toml` 并将权限设为 `0600`。确认服务进程的工作目录里没有同名 `server.toml` 覆盖它。

```toml
[server]
bind = "0.0.0.0:7000"
web_bind = "127.0.0.1:7400"
data_dir = "/var/lib/frphk"
vhost_http_bind = ""
vhost_https_bind = ""
punch_port = 7001
relay_only = false

[log]
level = "info"
```

依次执行 `sudo /usr/local/bin/frphk-server service install` 和 `sudo /usr/local/bin/frphk-server service start`。从 `sudo journalctl -u frphk-server` 查看首次安装码。在服务器本机打开[控制台](http://127.0.0.1:7400/)，或在操作电脑上建立 SSH 隧道。

```sh
ssh -N -L 7400:127.0.0.1:7400 admin@server.example.com
```

设置至少 10 个字符的独立管理员密码。限制日志访问权限。新配置默认使用 `web_bind = "127.0.0.1:7400"`。已有部署在放行端口前请先检查配置，保持控制台仅供内部管理使用。

## 选择监听端口

| 监听项 | 用途 | 开放范围 |
| --- | --- | --- |
| TCP `bind`，默认 7000 | 设备绑定与默认 TLS 控制连接 | 已绑定和正在绑定的设备 |
| TCP `web_bind`，示例为 7400 | 控制台和管理 API | 本机回环配合 SSH，或受保护的管理网络 |
| TCP `vhost_http_bind` 和 `vhost_https_bind` | 按 Host 发布网站，留空关闭 | 仅在发布网站时开放 |
| 应用的 TCP 或 UDP 端口 | 对应的公网应用 | 仅放行选中的端口。自动分配默认范围为 10000–30000 |
| UDP `punch_port` 至 `punch_port + 2`，默认 7001–7003 | STUN 与 NAT 探测 | 用于设备直连和浏览器 STUN。设为 `punch_port = 0` 可关闭探测 |
| UDP `quic_bind` | 可选 QUIC 控制连接，留空关闭 | 使用 `transport = "quic"` 的设备 |

客户端用设备控制端口加一推导第一个 UDP 探测端口，请保持两端配置一致。第二个端口用于映射探测，第三个端口用于发送锥型 NAT 测试响应。使用 QUIC 控制连接时，建议 TCP 和 UDP 使用相同的端口号，例如 `quic_bind = "0.0.0.0:7000"`。首次绑定仍需 TCP。

对于只有内网接口、通过公网地址映射的主机，`public_ip` 可以指定浏览器收到的 STUN 地址。DNS 和端口映射仍需单独配置。`relay_only = true` 要求设备间使用服务端中继。浏览器流量由独立的[智能直连](smart-direct.zh-CN.md)设置控制。

## 网站证书

1. 将测试域名解析到服务端。使用独立的 HTTP(S) 监听端口，或在已有 HTTPS 反向代理后部署并保留原始 Host。
2. 配置网站的 [HTTP 应用](publish-apps.zh-CN.md)。使用自定义域名即可。若使用自动子域名，还需设置 `subdomain_host` 和相应的 DNS 记录。
3. 使用内置 TLS 终止时，设置 `vhost_https_bind`。可同时提供 `vhost_tls_cert` 和 `vhost_tls_key`，或设置 `acme_email` 启用 ACME。服务端优先尝试本地证书文件。ACME 缓存位于 `data_dir/acme-cache`。提前规划 80 和 443 端口的公网验证路径，分别验证实际签发和续期。
4. 在浏览器检查证书链与域名。没有可用的公信证书配置时，服务端可能回落到设备证书，浏览器会警告。网站证书续期与设备绑定时固定的控制证书相互独立。

仅使用空闲的监听端口。更改网站监听配置可能中断现有请求。所需端口已有其他服务占用时，请换用独立测试主机。

## 备份与升级

安排维护窗口暂停服务，妥善保存 TOML 文件、整个 `data_dir` 和外部证书文件的副本。SQLite 如有附属文件也应一并保存。控制台导出的脱敏 JSON 仅包含部分应用定义，无法恢复设备身份或完整的服务端状态。

替换二进制并重启，核对已固定的服务端指纹、设备在线状态，并为每种路由发起一次实际请求。请同时保留旧二进制及其配套备份。数据库迁移后可能无法只回滚二进制。`memory_limit_mb` 按 MiB 设置 Go 运行时软上限，进程实际 RSS 需单独测量。
