# 绑定与更换设备

[English](enroll-devices.md) · [部署服务端](deploy-server.zh-CN.md) · [私密访问](private-access.zh-CN.md)

选择「添加设备」。每个绑定凭证有效期 15 分钟，只能使用一次。通过可信渠道获取服务端证书指纹。命令里的控制地址必须能从设备访问。如果通过 SSH 打开控制台，请把回环或通配监听地址替换成实际可达的服务器域名。

## 首次连接

在目标设备上选择源码仓库之外的工作目录，将解压或自行构建的客户端放入 `bin/`。在本地替换凭证和指纹，避免让凭证留在终端历史或共享日志中。

```sh
./bin/frphk-client enroll --server server.example.com:7000 \
  --token '<one-time-token>' --fingerprint '<sha256-fingerprint>' \
  --name demo-device --state-dir "$PWD/demo-device"
./bin/frphk-client run --config "$PWD/demo-device/client.toml"
```

绑定时，设备会在本地生成 Ed25519 身份密钥。请保护整个状态目录。`device.key` 保存私钥，`state.json` 保存设备 ID、证书指纹和配置缓存，`client.toml` 保存连接选项。省略 `--fingerprint` 会在初次连接时信任对方提供的证书，存在冒充风险。

在控制台确认设备在线，再发布一个[测试应用](publish-apps.zh-CN.md)并单独检查响应。设备确认版本表示已接受这份配置，个别应用或 TUN 初始化仍可能出错。

## 可选的直连路径

使用[异地组网](mesh.zh-CN.md)或私密访问直连时，在双方设备绑定命令中加入 `--p2p`，或在各自 `client.toml` 顶层设置 `p2p = true` 后重启客户端。控制连接默认使用 `tcp`。只有服务端已在 `server` 对应的端口启用 UDP 控制监听时，才应使用 `transport = "quic"`。控制连接选择与设备之间能否直连相互独立。

## 安装为系统服务

使用自带的 Linux 服务前，先把客户端安装到固定目录。生成的服务单元运行 `frphk-client run`，依次查找 `/etc/frphk/client.toml` 与 `/var/lib/frphk/client.toml`。若使用前面的自定义状态目录，请在服务配置中指定绝对路径 `state_dir`，并授予服务账户访问权限。启动服务前先停止前台进程。两个实例共用同一个身份会互相挤掉对方的会话。

```sh
sudo /usr/local/bin/frphk-client service install
sudo /usr/local/bin/frphk-client service start
sudo /usr/local/bin/frphk-client service status
```

## 常见问题

在 `client.toml` 顶层设置 `log_level = "debug"` 并重启，可收集诊断日志。客户端支持 `debug`、`info`、`warn` 和 `error`，不区分大小写。测试后恢复默认的 `info`。分享日志前请移除主机名、IP 地址与设备信息。

| 现象 | 检查项 |
| --- | --- |
| 凭证被拒绝 | 重新生成凭证，检查是否已被另一台设备使用 |
| 指纹不匹配 | 暂停连接并核对可信的服务端证书。更换数据目录可能导致重新生成证书 |
| 已绑定但离线 | 检查客户端是否使用正确的状态目录，以及选定的 TCP 或 UDP 控制入口是否可达 |
| 设备在线，单个应用出错 | 展开应用查看详情，修正地址、域名或端口，再发起新请求 |
| 设备丢失 | 在控制台撤销设备，检查相连设备并轮换可能泄露的应用凭证。用新的状态目录绑定替代设备 |

控制连接中断后，客户端会退避重连。缓存配置用于重连恢复。转发服务在使用期间仍依赖可用的网络路径。
