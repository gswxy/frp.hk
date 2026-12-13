# 绑定设备

每台需要发布应用或提供私密访问的设备都运行 `frphk-client` 后台服务。绑定完成后无需再碰设备——所有配置来自服务端控制台。

English version: [enroll-devices.md](enroll-devices.md).

## 1. 签发一次性绑定凭证

服务端控制台 →「添加设备」。控制台会显示:

- **凭证**(15 分钟有效、一次性、可撤销)
- **服务端控制地址**(`<host>:7000`)
- **服务端证书指纹**

## 2. 安装客户端

- Linux/macOS/BSD:安装脚本或对应平台的 Release 压缩包
- Windows:Release 压缩包;涉及服务安装的命令用管理员终端执行

## 3. 绑定

```sh
frphk-client enroll --server your-server.example.com:7000 \
    --token <控制台显示的凭证> \
    --fingerprint <控制台显示的指纹> \
    --name "家庭 NAS"
```

背后发生的事:

1. 客户端在**本地**生成 ed25519 身份,私钥永不离开设备(状态目录中 0600 权限保存)。
2. 通过 TLS(按你传入的指纹校验;不传则退回"首次信任",仅在网络不可被窃听的当下才安全)证明持有该一次性凭证。
3. 服务端完成绑定;客户端锁定服务端指纹,后续连接全部校验。

## 4. 安装为系统服务

```sh
frphk-client service install && frphk-client service start
```

自动选择 systemd(Linux)/ launchd(macOS)/ rc.d(BSD)/ Windows 服务管理器。开机自启、失败自动重启并带退避。

## 日常使用

- **无事可做。** 发布、暂停、删除应用都在控制台;设备在线时变更约一秒内生效。
- 休眠唤醒、网络切换、IP 变化后**自动重连**(抖动指数退避)。服务端短暂不可达时,客户端按本地缓存的上一份有效配置继续服务。
- **更换/重绑设备**:控制台撤销旧设备,删除设备状态目录(默认 `/var/lib/frphk`),用新凭证重新绑定。
- **设备丢失**:控制台撤销;数秒内断开其会话,之后拒绝其认证。

## 排障速查

| 现象 | 含义 / 处理 |
| --- | --- |
| token is invalid, already used, or expired | 控制台重新签发凭证 |
| fingerprint mismatch | 服务端重装导致证书重新生成;用新指纹重新绑定(或更新本地 state.json 中锁定的指纹) |
| 服务在跑但控制台显示离线 | 检查 7000 端口连通性与控制地址;看 `journalctl -u frphk-client` 或 `frphk-client status` |
| 应用显示"本地应用无响应" | 客户端健康检查连不上本地服务;检查应用本地地址与服务是否在运行 |
