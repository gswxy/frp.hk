# Test smart direct on a public website

[简体中文](smart-direct.zh-CN.md) · [Publishing applications](publish-apps.md) · [Security model](security.md)

**Experimental and off by default.** The first page is served through the HTTP proxy. Once the page loads, its browser may open a WebRTC data channel to the device and use a Service Worker for later public downloads. Visitors install no software. **Direct negotiation can reveal the origin's network addresses.** Leave the feature off if this is unacceptable.

## What was verified

A Chrome field test reached `direct+worker` with a remote provider. One 1 MiB download and two 1,024-byte ranges passed digest checks. The device reported 1,050,624 direct bytes. After closing the channel, HTTP returned 200 with the same full-file SHA-256. The first page and signaling used SSH port forwarding to a localhost secure context. This check leaves public HTTPS and other browsers unverified.

## Prepare a test origin

1. Upgrade the server and the provider client together. The signaling format has changed. Reload the test page after the upgrade. Use a dedicated, public, read-only test site with an HTML page and a plain `/check.bin` file smaller than 32 MiB. Record its SHA-256 at the origin. Avoid any site whose protection depends on authentication, IP filtering or a proxy on the public path.
2. Verify that [ordinary HTTP routing](publish-apps.md) already works. Keep a normal HTTP path available. For external visitors use a trusted HTTPS certificate. For a local test, bind a separate virtual host to `app.localhost`, forward the HTTP listener to loopback if needed, and check `window.isSecureContext`. A certificate warning does not establish trust.
3. Configure reachable self-hosted STUN via `punch_port`. For a server behind a public IP mapping, set `public_ip` to its reachable address. Confirm that the UDP listener is available. The app setting controls browser acceleration separately from `p2p` for device-to-device paths.
4. Edit the HTTP app and enable **Smart direct**. `p2p_hide_origin = true` takes precedence over `p2p_enabled`. A site with an existing root Service Worker should keep its own worker. Do not weaken its content security policy for this test.

Use a GET returning status 200 and an uncompressed `text/html` page up to 4 MiB with a closing head tag or an opening body tag. The server skips injection when a Content-Security-Policy header is present. Preserve the Host and the original HTTP or HTTPS scheme up to FRP.HK. If a proxy terminates TLS and forwards plain HTTP, the signaling Origin check can fail. Reserve the `/.frphk/` URL prefix for FRP.HK.

## Verify each stage

Open the test site in a fresh browser profile. Use the Network panel with caching disabled.

| Stage | Evidence |
| --- | --- |
| First page | The HTML is returned by the proxy and loads `/.frphk/boot.js` |
| Signaling | The `session`, `offer` and `answer` requests under `/.frphk/api/` succeed. Redact tokens and SDP from shared logs |
| Direct path | The data channel opens, `/.frphk/sw.js` controls the page and `window.__frphkState.mode` becomes `direct+worker` |
| Data | A subsequent asset request has `X-FRPHK-Direct: 1`. Compare the body digest with the origin and `X-FRPHK-SHA256` |
| Accounting | In the authenticated console, compare `GET /api/stats/direct` → `web` → app ID before and after. Allow time for the provider to report |

Run this in the test page's developer console. A successful HTTP status alone cannot tell you which path delivered the file.

```js
const r = await fetch('/check.bin', { cache: 'no-store', credentials: 'omit' })
const bytes = await r.arrayBuffer()
const digest = new Uint8Array(await crypto.subtle.digest('SHA-256', bytes))
console.table({
  status: r.status,
  bytes: bytes.byteLength,
  direct: r.headers.get('X-FRPHK-Direct'),
  advertised: r.headers.get('X-FRPHK-SHA256'),
  received: Array.from(digest, b => b.toString(16).padStart(2, '0')).join('')
})
```

If the origin supports byte ranges, repeat with `headers: { Range: 'bytes=0-1023' }` in the fetch options and verify status 206, Content-Range and the first 1024 bytes. Then close the test channel or disable smart direct and retry with an uncached request. The ordinary HTTP response should contain the same bytes without the direct marker. For a clean retest, close the test profile and open a fresh one.

## Run the opt-in browser test

With Node.js, a Playwright module resolvable from `test/e2e/browser.cjs` and an installed Chromium, run the following from the repository root. Set `CHROME_BIN` if using a separate browser executable. Ordinary `go test ./...` skips this test.

```sh
FRPHK_BROWSER=1 go test ./test/e2e -run '^TestBrowserDirect$' -count=1 -v -timeout 120s
```

The test starts a local origin, checks a full download and concurrent ranges, closes the channel to exercise HTTP fallback and checks device reports. Public NAT traversal and certificate issuance require separate tests.

## Eligibility and limits

- Use same-origin GETs for public assets with supported extensions, including `.bin`, `.zip`, `.png` and `.mp4`. Use at most one byte range. Query strings, authenticated or private content, login, payment, WebSocket, page navigation and API traffic belong on the regular HTTP path.
- The provider checks the selected app, token digest, relative path and response. HTML, redirects, encoded bodies, cookies set by the origin and `private` or `no-store` responses are excluded. A slow or unavailable direct path should fall back to HTTP.
- Sessions last up to 90 seconds from issuance, including channel setup and transfers. They are bound to the application, host and observed source IP. A transfer that runs past the session deadline can fall back to HTTP. The server retains at most 1024 negotiations. The provider allows up to 128 active sessions and 6 concurrent requests per channel, with a 32 MiB response limit per transfer. The server sends only a SHA-256 token digest, host and expiry with the offer to the selected device. Its HMAC key stays on the server. The browser checks each file digest before delivery.
- The direct byte count measures provider traffic. It does not account for retries, fallback downloads, control overhead or bytes that might otherwise have been cached. Measure server egress separately when calculating savings.
