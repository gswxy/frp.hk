# Deploying the FRP.HK server

This guide assumes a Linux server (any amd64/arm64 VPS works). Other
platforms follow the same steps with the native binary; see
[platforms.md](platforms.md) for their exact verification status.

简体中文版本见 [deploy-server.zh-CN.md](deploy-server.zh-CN.md).

## 1. Install

One line (installs the binary, writes `/etc/frphk/server.toml`, and
registers a systemd service):

```sh
sudo sh -c "$(curl -fsSL https://frp.hk/install-server.sh)"
```

Manual install:

```sh
# pick the archive for your OS/arch from:
# https://github.com/gswxy/frp.hk/releases
wget https://github.com/gswxy/frp.hk/releases/latest/download/frphk-linux-amd64.tar.gz
sha256sum -c <(grep 'frphk-linux-amd64.tar.gz$' checksums.txt)   # verify!
tar -xzf frphk-linux-amd64.tar.gz
sudo install -m0755 frphk-linux-amd64/frphk-server /usr/local/bin/
sudo frphk-server init          # writes /etc/frphk/server.toml
sudo frphk-server service install && sudo frphk-server service start
```

## 2. First-run setup

`frphk-server` prints a **one-time setup code** to the log on first
start (visible via `journalctl -u frphk-server | grep setup_code`).

Open the console:

```
http://<your-server>:7400
```

Enter the setup code and set an administrator password (≥10 chars).
The code is single-use and disappears after setup.

## 3. Network checklist

| Port | Purpose | Open to |
| --- | --- | --- |
| 7000 (config `bind`) | Device control plane (TLS) | the internet, if devices enroll over WAN |
| 7400 (config `web_bind`) | Admin console + management API | restrict via firewall or reverse proxy; see below |
| 80 / 443 (`vhost_http_bind` / `vhost_https_bind`) | HTTP/HTTPS front door | the internet, if you publish websites |
| app ports (10000–30000 by default) | Published TCP/UDP applications | the internet, per app |

The console is protected by argon2id-authenticated sessions, login rate
limiting and CSRF headers, but defense in depth applies: either bind
`web_bind` to localhost and use an SSH tunnel / reverse proxy with its
own TLS, or expose it knowingly and keep strong credentials.

## 4. Configure your domain (optional)

For HTTP applications with nice hostnames:

1. Point a DNS A/AAAA record at your server (e.g. `demo.example.com`).
2. In the console → Settings, set:
   - `public_host`: the hostname shown to users for access addresses.
   - `subdomain_host`: e.g. `demo.example.com` — applications can then
     claim `<name>.demo.example.com`.
   - `vhost_http_bind` / `vhost_https_bind`: e.g. `:80` / `:443`
     (empty disables the front door).
3. Settings changes apply immediately and are written back to the
   config file.

HTTPS today serves the server's self-signed certificate (clients pin
its fingerprint, so device traffic is unaffected); browser visitors
see a certificate warning. Automatic ACME certificates are on the
roadmap. If you need trusted HTTPS today, terminate TLS on your own
reverse proxy and forward to the HTTP vhost port.

## 5. Backups and migration

- Data lives in `data_dir` (`/var/lib/frphk` by default): SQLite
  database + server certificate. Back up that directory.
- The console offers a redacted backup export (no secrets); devices
  must re-enroll after restoring onto a fresh server because device
  keys stay on the devices.
- Upgrades: replace the binary and restart the service. Config and
  database versions are migrated automatically; downgrades across
  schema versions are not supported.

## 6. Upgrades and uninstall

```sh
sudo frphk-server service stop
sudo install -m0755 frphk-server-new /usr/local/bin/frphk-server
sudo frphk-server service start

# full uninstall (removes service, binary; keeps your data dir)
sudo frphk-server service uninstall
sudo rm /usr/local/bin/frphk-server
sudo rm -rf /etc/frphk /var/lib/frphk   # only if you mean it
```

Uninstalling the server never touches devices; they simply go offline
and reconnect when you deploy a server again.
