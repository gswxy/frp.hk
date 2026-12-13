# 部署 FRP.HK 服务端

本指南假设一台 Linux 服务器(任意 amd64/arm64 VPS 均可)。其他平台步骤相同、更换为对应原生二进制即可;其实际验证状态见 [platforms.md](platforms.md)。

English version: [deploy-server.md](deploy-server.md).

## 1. 安装

一行安装(安装二进制、生成 `/etc/frphk/server.toml`、注册 systemd 服务):

```sh
sudo sh -c "$(curl -fsSL https://frp.hk/install-server.sh)"
```

手动安装:

```sh
# 从 Releases 选择你系统/架构对应的压缩包:
# https://github.com/gswxy/frp.hk/releases
wget https://github.com/gswxy/frp.hk/releases/latest/download/frphk-linux-amd64.tar.gz
sha256sum -c <(grep 'frphk-linux-amd64.tar.gz$' checksums.txt)   # 校验!
tar -xzf frphk-linux-amd64.tar.gz
sudo install -m0755 frphk-linux-amd64/frphk-server /usr/local/bin/
sudo frphk-server init          # 生成 /etc/frphk/server.toml
sudo frphk-server service install && sudo frphk-server service start
```

## 2. 首次初始化

`frphk-server` 首次启动会在日志里打印**一次性安装码**(`journalctl -u frphk-server | grep setup_code` 可见)。

浏览器打开控制台:

```
http://<你的服务器>:7400
```

输入安装码并设置管理员密码(至少 10 位)。安装码一次性使用,初始化完成后即失效。

## 3. 网络清单

| 端口 | 用途 | 放行范围 |
| --- | --- | --- |
| 7000(配置 `bind`) | 设备控制平面(TLS) | 若设备从公网接入则放行公网 |
| 7400(配置 `web_bind`) | 管理控制台 + 管理 API | 建议通过防火墙或反向代理限制,见下 |
| 80 / 443(`vhost_http_bind` / `vhost_https_bind`) | HTTP/HTTPS 前置入口 | 若发布网站则放行公网 |
| 应用端口(默认 10000–30000) | 已发布的 TCP/UDP 应用 | 按应用逐个放行 |

控制台已有 argon2id 会话认证、登录限流与 CSRF 防护,但仍建议纵深防御:把 `web_bind` 绑定到 127.0.0.1 后用 SSH 隧道或自带 TLS 的反向代理访问;或明确知情后直接暴露并保持强口令。

## 4. 配置域名(可选)

要用好记的域名发布 HTTP 应用:

1. 给服务器添加 DNS A/AAAA 记录(如 `demo.example.com`)。
2. 控制台 → 设置中填写:
   - `public_host`:访问地址中展示给用户的主机名。
   - `subdomain_host`:如 `demo.example.com`,应用即可使用 `<名字>.demo.example.com`。
   - `vhost_http_bind` / `vhost_https_bind`:如 `:80` / `:443`(留空关闭该入口)。
3. 设置修改立即生效,并写回配置文件。

当前 HTTPS 入口使用服务端自签证书(设备端通过指纹锁定不受影响);浏览器访问会出现证书告警。ACME 自动证书在路线图中。若今天就需要受信任的 HTTPS,可在自有反向代理上终止 TLS 后转发到 HTTP vhost 端口。

## 5. 备份与迁移

- 数据都在 `data_dir`(默认 `/var/lib/frphk`):SQLite 数据库 + 服务端证书。备份该目录即可。
- 控制台提供脱敏备份导出(不含任何密钥);由于设备密钥保存在设备本地,恢复到全新服务器后设备需要重新绑定。
- 升级:替换二进制并重启服务。配置与数据库版本自动迁移;不支持跨数据库版本的降级。

## 6. 升级与卸载

```sh
sudo frphk-server service stop
sudo install -m0755 frphk-server-new /usr/local/bin/frphk-server
sudo frphk-server service start

# 完整卸载(移除服务与二进制;保留你的数据目录)
sudo frphk-server service uninstall
sudo rm /usr/local/bin/frphk-server
sudo rm -rf /etc/frphk /var/lib/frphk   # 确认不要数据了再执行
```

卸载服务端不会触碰任何设备:它们只会离线,重新部署服务端后自动恢复连接。
