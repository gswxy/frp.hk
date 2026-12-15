# Security Policy / 安全政策

## Reporting a vulnerability / 报告漏洞

Please do **not** open a public issue for security vulnerabilities.
Use GitHub's "Report a vulnerability" button on the Security tab of the
repository, or contact the maintainers privately through GitHub.

请勿通过公开 Issue 报告安全漏洞。请使用仓库 Security 标签页的
"Report a vulnerability" 私密渠道。

Include: affected version/commit, environment, reproduction steps, and
impact assessment. We aim to respond within 7 days and will publish an
advisory after a fix ships.

## Supported versions / 受支持版本

| Version | Support |
| ------- | ------- |
| latest release | security fixes |
| older releases | none (upgrade) |

## Security model summary / 安全模型概要

Use a trusted server and verify its certificate fingerprint when enrolling each device. The device signs a fresh challenge with its local Ed25519 key. Restrict access to the console, private entry ports, device keys and server backups. Relays can read unencrypted application data. Direct paths can disclose network addresses to peers. Read the [security model](docs/security.md) before exposing a service or enabling experimental features.

使用可信的服务端，绑定每台设备时核实服务端证书指纹。设备通过本地 Ed25519 密钥对新的挑战值签名。请限制对控制台、私密入口端口、设备密钥及服务端备份的访问。中继可以读取未加密的应用数据，直连可能向对端披露网络地址。发布服务或启用实验功能前，请阅读[安全模型](docs/security.zh-CN.md)。
