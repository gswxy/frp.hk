# Publish an application

[简体中文](publish-apps.zh-CN.md) · [Enroll a device](enroll-devices.md) · [Smart direct](smart-direct.md)

Start the local service first. From the device that runs `frphk-client`, confirm that the address and port actually respond. Then choose **New app** in the console, select that device, and enter its local service address. Use `host:port`, such as `127.0.0.1:8080`.

## Select an endpoint

| Kind | Public endpoint | Use |
| --- | --- | --- |
| `tcp` | Dedicated TCP port | Stream services. Use application authentication for sensitive services |
| `udp` | Dedicated UDP port | Datagram services. A full per-peer queue drops packets |
| `http` | Shared HTTP(S) listener selected by the Host header | Website with a plain HTTP origin. The server can terminate HTTPS |
| `tls` | Dedicated TCP port | TLS passthrough to a service that owns its certificate |
| `stcp` | No public listener | [Private TCP entry](private-access.md) on another enrolled device |

Leave the public port empty to request automatic allocation. The allocator uses the configured range. Check the actual listener and firewall after saving. A port already in use by an unrelated process can still fail to bind.

## Use a domain

- Enter a full hostname such as `files.example.com`, or a single subdomain label such as `files` when `subdomain_host` is configured. Direct the corresponding DNS record to the server.
- Enter only hostnames in **Custom domains**. Omit schemes, ports, paths and wildcard prefixes. Mixed case and one trailing root dot are normalized. Bare `localhost` and double trailing dots are rejected. Use `app.localhost` for a local browser test with a loopback listener.
- Create, edit and enable all validate the resulting app before saving. A rejected edit returns HTTP 400 with `config.invalid` and leaves the previous configuration in place. If an existing database contains an invalid app, the server skips it and reports the reason. Other valid apps keep receiving configuration.
- When using a nonstandard front-door port, include it explicitly in the URL. Confirm the Host route before attempting ACME or smart direct.

```sh
curl --fail --show-error -H 'Host: demo.example.com' http://127.0.0.1:8088/
```

## Read status in context

**Device offline** means there is no live control session. **Config applying** means the acknowledged version is behind. **App error** has details in the expanded row. Repair the invalid fields, save, and retry with the affected app's URL or port.

A local health check uses TCP, normally every 30 seconds. It tests whether a connection opens, without checking application content. A UDP-only service needs a protocol-specific test. If the health check is off or has yet to run, confirm service availability with an actual request.

Clear the bandwidth field in the console or set `max_mbps` to zero via the app API to disable rate limiting. For a positive value the server limits public TCP and TLS traffic and each HTTP stream. The provider limits each smart-direct download. UDP has no equivalent cap. Use host or network policy for an aggregate quota across devices, protocols or parallel downloads.
