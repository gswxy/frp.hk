# FRP.HK · Hybrid Kernel

**Beyond Reverse Proxy.** Next-generation self-hosted networking.

[简体中文](README.zh-CN.md) · [Website](https://frp.hk) · [GitHub Releases](https://github.com/gswxy/frp.hk/releases) · [Changelog](CHANGELOG.md)

Run one server and one background client on each enrolled device. The embedded console publishes a service, grants another device private access or connects devices on a virtual network. Hybrid Kernel can negotiate a direct peer path or relay traffic through your server.

**v0.2.0-alpha.1** is intended for testing. Keep critical workloads on a proven path. FRP.HK is an independent Apache-2.0 project, unaffiliated with [frp](https://github.com/fatedier/frp). Each project has its own protocol and configuration format.

## Pick the path for your traffic

| Goal | How it works | Evidence and limits |
| --- | --- | --- |
| Publish an app | Forward a TCP or UDP port, or route HTTP by hostname | Automated end-to-end tests and Linux field checks |
| Host HTTPS | Supply a certificate or configure ACME. Use `tls` for dedicated-port passthrough | Implemented. Public certificate issuance and renewal need site-specific verification |
| Keep a TCP service private | Assign an STCP visitor to another enrolled device | Relay and half-close tested. Direct QUIC paths depend on the network |
| Connect multiple devices | TUN interface, IPv4 addresses, peer links, subnet routes and ACLs | Experimental. One 18 MiB Linux TUN relay transfer matched SHA-256 across networks |
| Offload web downloads | Smart direct tries a browser-to-device WebRTC data channel after the first page load | Experimental, off by default. Chrome verified a direct download, ranges and HTTP fallback. Visitors may learn the origin IP |
| Join from a phone | Experimental relay-only mesh with individual IPv4 peer routes | Android test APK built. iOS and HarmonyOS need native platform verification |

See the [platform matrix](docs/platforms.md) for build status. IPv6 remains untested on a real network.

## Try one HTTP app

The example uses a Linux server and an enrolled device. Only the device control port needs to be reachable from the device. Both the console and the demo HTTP listener stay on server loopback.

### 1. Get the two binaries

Download a matching server and client from [v0.2.0-alpha.1](https://github.com/gswxy/frp.hk/releases/tag/v0.2.0-alpha.1), or build from source with Go 1.26.4 and Make. The build embeds the console already in this repository.

```sh
make build VERSION=v0.2.0-alpha.1
go test ./... -count=1 -timeout 180s
```

### 2. Start the server

On each machine, create a fresh working directory **outside the checkout** and put the corresponding binary in `bin/` there. This keeps generated keys out of the repository. On the server, run the following once and keep it running. Subsequent starts need only the final command.

```sh
umask 077
mkdir -p demo-server
cat > demo-server/server.toml <<'TOML'
[server]
bind = "0.0.0.0:7000"
web_bind = "127.0.0.1:7400"
vhost_http_bind = "127.0.0.1:8088"
data_dir = "./demo-server/data"
punch_port = 0
TOML
./bin/frphk-server run --config ./demo-server/server.toml
```

On the same machine, open [the console](http://127.0.0.1:7400/). For a remote server, run this tunnel on the workstation first and leave it open.

```sh
ssh -N -L 7400:127.0.0.1:7400 -L 8088:127.0.0.1:8088 admin@server.example.com
```

Enter the setup code from the server log and set an administrator password. Choose **Add device**. Use the token within 15 minutes and verify the certificate fingerprint.

### 3. Enroll and run the device

On the device, replace the server name and both quoted placeholders. Use a fresh state directory and keep it private.

```sh
./bin/frphk-client enroll --server server.example.com:7000 \
  --token '<one-time-token>' --fingerprint '<sha256-fingerprint>' \
  --name demo-device --state-dir "$PWD/demo-device"
./bin/frphk-client run --config "$PWD/demo-device/client.toml"
```

### 4. Verify the route

Choose **New app** → the device → **Web service**. Set the local address to a running HTTP service on the device, such as `127.0.0.1:8080`. Use `demo.example.com` as a custom domain. From the workstation, test the listener through the tunnel without changing DNS.

```sh
curl --fail --show-error -H 'Host: demo.example.com' http://127.0.0.1:8088/
```

You should receive the origin's response. The Host header selects the route. To publish it outside the tunnel, follow the [deployment guide](docs/deploy-server.md).

## Guides

- [Deploy and back up the server](docs/deploy-server.md) · [Enroll or replace a device](docs/enroll-devices.md)
- [Publish apps](docs/publish-apps.md) · [Configure private access](docs/private-access.md)
- [Set up a virtual network](docs/mesh.md) · [Test smart direct](docs/smart-direct.md)
- [Security model](docs/security.md) · [Platform matrix](docs/platforms.md) · [Mobile clients](docs/mobile.md)
- [Compatibility with frp](docs/frp-compat.md) · [Benchmark methodology](bench/README.md)

[Apache-2.0 license](LICENSE) · [Third-party notices](NOTICE) · [Report a security issue](SECURITY.md)
