# Deploy the server on Linux

[简体中文](deploy-server.zh-CN.md) · [Overview](../README.md) · [Security model](security.md)

Use a host you control with an available TCP control port. For a temporary foreground test, use the [quick start](../README.md). The following example uses a dedicated systemd host and a matching Linux amd64 archive. Adjust the architecture to match your host.

## Install and initialize

If using [GitHub Releases](https://github.com/gswxy/frp.hk/releases), get the archive and `checksums.txt` from the same release. Confirm the checksum entry matches before extracting.

```sh
grep ' frphk-linux-amd64.tar.gz$' checksums.txt | sha256sum -c - &&
  tar -xzf frphk-linux-amd64.tar.gz &&
  sudo install -m 0755 frphk-linux-amd64/frphk-server /usr/local/bin/frphk-server
```

For a source build, use `make build VERSION=v0.2.0-alpha.1` and install `bin/frphk-server` instead. Create `/etc/frphk/server.toml` with mode `0600`. The working directory of the example service must contain no competing `server.toml`.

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

Run `sudo /usr/local/bin/frphk-server service install`, then `sudo /usr/local/bin/frphk-server service start`. Inspect `sudo journalctl -u frphk-server` for the first-run setup code. Open [the console](http://127.0.0.1:7400/) on the server, or use an SSH tunnel from the workstation.

```sh
ssh -N -L 7400:127.0.0.1:7400 admin@server.example.com
```

Set a unique administrator password of at least 10 characters. Restrict log access. New configurations default to `web_bind = "127.0.0.1:7400"`. Review existing installations before opening any firewall ports. Keep the console private.

## Choose listeners

| Listener | Purpose | Exposure |
| --- | --- | --- |
| TCP `bind`, default 7000 | Enrollment and default TLS control | Enrolled devices and devices being set up |
| TCP `web_bind`, port 7400 here | Console and management API | Loopback via SSH or a secured administration network |
| TCP `vhost_http_bind` and `vhost_https_bind` | Websites by Host, off when empty | Only if publishing websites |
| TCP or UDP app port | Each public application | Open selected ports only. Automatic allocation defaults to 10000–30000 |
| UDP `punch_port` through `punch_port + 2` (7001–7003 by default) | STUN and NAT probes | For peer paths and browser STUN. Set `punch_port = 0` to disable probes |
| UDP `quic_bind` | Optional QUIC control, off when empty | Devices using `transport = "quic"` |

Clients derive the first UDP probe port from the device control port plus one. Keep those values aligned. The next port is for the second mapping probe. The third sends the cone-test response. For QUIC control use the same numeric port for TCP and UDP, e.g. `quic_bind = "0.0.0.0:7000"`. Enrollment still uses TCP.

`public_ip` overrides the address advertised for browser STUN on hosts with a private interface and a public mapping. It does not configure DNS or forward ports. `relay_only = true` requests server relay for device peers. Use the separate [smart direct](smart-direct.md) controls for browser traffic.

## Website certificates

1. Point a test hostname at the server. Use a dedicated HTTP(S) listener or place FRP.HK behind an existing HTTPS proxy that preserves the original Host.
2. Configure the site's [HTTP app](publish-apps.md). A custom domain is sufficient. For automatic subdomains, set `subdomain_host` and configure the corresponding DNS records.
3. For built-in TLS termination, set `vhost_https_bind`. Provide both `vhost_tls_cert` and `vhost_tls_key`, or set `acme_email` for ACME. The server tries local files first. ACME uses the cache under `data_dir/acme-cache`. Plan for the public challenge endpoints on ports 80 and 443, and verify actual issuance and renewal separately.
4. Check the certificate chain and hostname in a browser. With no usable public certificate configuration the server can fall back to its device certificate, which causes a browser warning. Device enrollment pins the control certificate independently of website renewal.

Only use free listener ports. Changing virtual-host listeners can interrupt active requests. Test on a separate host if another service owns the required ports.

## Back up and upgrade

Stop the service during a planned maintenance window. Protect a complete copy of the TOML file, `data_dir`, and any external certificate files. Include the SQLite side files if present. The console's redacted JSON export contains selected app definitions and cannot restore device identities or the full server state.

Replace the binary, restart and verify the pinned server fingerprint, online devices and one real request per route type. Keep the previous binary and its matching backup together. A schema migration may prevent a binary-only rollback. `memory_limit_mb` sets a Go runtime soft limit in MiB. Measure process RSS separately.
