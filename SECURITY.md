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

- Device identity: each device holds an ed25519 keypair generated on the
  device; the server authenticates devices by signing a fresh nonce.
- Server authentication: clients pin the SHA-256 fingerprint of the
  server certificate at enrollment; TLS connections fail hard on
  mismatch. Supplying the fingerprint explicitly at enrollment (the
  console shows it) is strongly recommended.
- Control plane: TLS 1.2+ (1.3 negotiated), single multiplexed channel.
- Admin console: argon2id password hashing, rate-limited login,
  SameSite=Strict session cookies stored hashed server-side, CSRF
  protection via a custom header, hardened response headers.
- Secrets: enrollment tokens, console sessions and access secrets are
  stored only as hashes; plaintext secrets are shown exactly once.
- Enforcement: bandwidth limits and port allocation are enforced on the
  server, independent of client behavior.
- Telemetry: none. The server and client never contact frp.hk or any
  third-party service.

See docs/security.md for the full threat model.
