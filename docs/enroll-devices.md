# Enrolling devices (绑定设备)

Every device that publishes applications or provides private access runs
`frphk-client` as a background service. It never needs to be touched
again after enrollment — all configuration comes from the server
console.

## 1. Issue a one-time enrollment token

Server console → **Add device** (添加设备). The console shows:

- a **token** (valid for 15 minutes, single use, revocable),
- the **server control address** (`<host>:7000`),
- the **server certificate fingerprint**.

## 2. Install the client

- **Linux/macOS/BSD**: `https://frp.hk/install-client.sh` script or the
  release archive for your platform.
- **Windows**: release archive; run commands from an elevated prompt
  where service installation is involved.

## 3. Enroll

```sh
frphk-client enroll --server your-server.example.com:7000 \
    --token <token-from-console> \
    --fingerprint <fingerprint-from-console> \
    --name "Home NAS"
```

What happens:

1. The client generates an ed25519 identity **locally**; the private
   key never leaves the device (stored 0600 in the state directory).
2. Over TLS (verified against the fingerprint you passed — omitting it
   falls back to trust-on-first-use, which is safe only if nobody can
   intercept your network at that moment), the client proves possession
   of the enrollment token.
3. The server binds the device, and the client pins the server
   fingerprint for all future connections.

## 4. Install as a service

```sh
frphk-client service install && frphk-client service start
```

This uses systemd (Linux), launchd (macOS), rc.d (BSD) or the Windows
Service Control Manager. Auto-start on boot, restart on failure with
backoff.

## Day-to-day

- **Nothing to do.** Publishing apps, pausing, removing — all in the
  console; changes push to devices within a second when online.
- **Reconnects** after sleep, network switches or IP changes are
  automatic (jittered exponential backoff). The client keeps serving
  its last-known-good configuration locally when the server is briefly
  unreachable.
- **Replace/re-bind a device**: revoke the old entry in the console,
  delete the device's state directory (`/var/lib/frphk` by default) and
  enroll again with a fresh token.
- **Lost device**: revoke it in the console; its session is cut within
  seconds and authentication is refused afterwards.

## Troubleshooting

| Symptom | Meaning / fix |
| --- | --- |
| `token is invalid, already used, or expired` | issue a new token in the console |
| `fingerprint mismatch` | the server was reinstalled and regenerated its certificate; re-enroll with the new fingerprint (or update the pinned one in `state.json`) |
| service runs but console shows offline | check port 7000 reachability and the control address; `journalctl -u frphk-client` or `frphk-client status` |
| app shows "local application unreachable" | the client's health check cannot connect to the local service address; check the app's local address and whether the service is running |
