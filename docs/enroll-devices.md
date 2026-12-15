# Enroll and replace a device

[简体中文](enroll-devices.zh-CN.md) · [Server deployment](deploy-server.md) · [Private access](private-access.md)

Choose **Add device**. Each enrollment token is usable once for 15 minutes. Obtain the server certificate fingerprint through a trusted channel. The address in the command must be reachable from the device. Replace loopback or a wildcard listen address with the server's actual control hostname if you opened the console through SSH.

## First connection

On the device, work outside the source checkout. Place the extracted or locally built client in `bin/`. Substitute your token and fingerprint locally. Avoid saving the token in terminal history or sharing the command in logs.

```sh
./bin/frphk-client enroll --server server.example.com:7000 \
  --token '<one-time-token>' --fingerprint '<sha256-fingerprint>' \
  --name demo-device --state-dir "$PWD/demo-device"
./bin/frphk-client run --config "$PWD/demo-device/client.toml"
```

Enrollment generates an Ed25519 device identity locally. Protect the entire state directory. `device.key` holds the private key, `state.json` holds the device ID, pin and cached configuration, and `client.toml` holds connection preferences. Omitting `--fingerprint` uses trust on first use and leaves the first connection vulnerable to impersonation.

In the console, check that the device is online. Publish a [test app](publish-apps.md) and check its response separately. A version acknowledgement means the device accepted the configuration. Individual apps or TUN setup can still fail.

## Optional peer paths

For [mesh](mesh.md) and direct private access, add `--p2p` during enrollment or set `p2p = true` in the top level of `client.toml` and restart. Enable it on both endpoints. The device's control transport defaults to `tcp`. Choose `transport = "quic"` only after enabling the server's UDP control listener on the port in `server`. Changing this setting affects the control session independently of whether peers can connect directly.

## Run as a service

For the stock Linux service, install the client in a persistent location first. The generated unit runs `frphk-client run`. It looks for `/etc/frphk/client.toml` and then `/var/lib/frphk/client.toml`. When following the custom state-directory example above, provide a service configuration with the absolute `state_dir` and grant the service account access. Stop the foreground process before starting the service. Two instances sharing one identity will replace each other's session.

```sh
sudo /usr/local/bin/frphk-client service install
sudo /usr/local/bin/frphk-client service start
sudo /usr/local/bin/frphk-client service status
```

## Troubleshooting

Set `log_level = "debug"` at the top level of `client.toml` and restart to collect diagnostics. The client accepts `debug`, `info`, `warn` and `error` regardless of case. Return to the default `info` after testing. Redact hostnames, IP addresses and device details before sharing logs.

| Symptom | Check |
| --- | --- |
| Token rejected | Request a fresh token. Check whether another device already used it |
| Fingerprint mismatch | Stop and compare against the server's trusted certificate. A changed data directory can generate a different certificate |
| Enrolled but offline | Verify the client is running with the expected state directory and that its selected TCP or UDP control endpoint is reachable |
| Device online, one app in error | Expand the app in the console. Fix the address, hostname or port, then verify a new request |
| Device lost | Revoke it in the console. Check connected peers and rotate exposed application credentials. Enroll a replacement with a fresh state directory |

The client retries a lost connection with backoff. Configuration is cached for reconnects. Forwarded services need a working path while in use.
