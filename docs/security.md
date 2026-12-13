# Security model

This document states FRP.HK's trust boundaries and the mechanisms that
enforce them, as implemented in v0.1-alpha. Items marked *planned* are
not claims.

## Actors and trust boundaries

```
 Internet visitor ──── public ports/vhost ────▶ SERVER ◀──── TLS control ──── DEVICES
                                              (your box)      data streams
```

- **Server**: runs where you decide. Holds device public keys, app
  config, hashed secrets. If an attacker fully compromises the server
  OS, they control everything the server controls (standard for
  self-hosted infrastructure); the design goal is that no lesser
  compromise should suffice.
- **Device (client)**: holds only its own identity key and its
  last-known-good config. Compromising one device must not grant
  access to others.
- **Console admin**: password gate to full configuration control.

## Authentication

- **Device → server**: the device presents its ID and signs a fresh
  32-byte server nonce with its ed25519 key (context-prefixed to make
  signatures protocol-bound; nonce ≥16 bytes enforced). Private keys
  are generated on the device and never transmitted.
- **Enrollment**: only via one-time tokens (32 bytes of CSPRNG, shown
  once, stored SHA-256-hashed, 15-minute TTL, single-use enforced with
  an atomic compare-and-consume, revocable).
- **Server → device**: clients pin the SHA-256 fingerprint of the
  server certificate learned at enrollment. TLS (1.2 floor, 1.3
  negotiated) fails hard on mismatch — no public CA dependency, no
  silent trust. Supplying the fingerprint at enrollment time (the
  console shows it next to the token) closes the last MITM window.
- **Console admin**: argon2id (64 MiB, t=1, p=4) password hash; login
  rate-limited per IP; sessions are 256-bit random tokens, stored
  hashed, HttpOnly + SameSite=Strict cookies, 12h sliding expiry,
  Secure flag when served over TLS.

## Authorization and isolation

- Default deny: a device can only affect the applications assigned to
  it; a visitor can only reach its configured target; revoked devices
  fail authentication and have live sessions dropped within seconds.
- Public listeners are registered per application with conflict
  checks; one application's failure does not affect others (single
  connection failures never crash the engine).
- Admin console is a separate port from business traffic; mutating API
  calls require the CSRF custom header and same-origin checks;
  response headers are hardened (nosniff, DENY framing, restrictive
  CSP, no referrer).

## Data protection

- Control channel and forwarded traffic travel inside TLS; UDP
  datagrams are length-framed inside the same channel.
- Secrets at rest: access secrets, enrollment tokens and console
  sessions are stored hashed. Plaintext secrets are shown exactly
  once at creation. Backups exported via the API are redacted.
- Device config caches on disk (client) contain no credentials beyond
  what the control plane already enforces; file mode 0600.

## Resource enforcement

- Bandwidth limits and port allocation are enforced **server-side**;
  clients cannot opt out. Counters are atomic and never block the
  data path. Listeners, sessions and buffers are bounded; per-UDP-peer
  sessions idle out after 90s; reconnect storms face jittered
  exponential backoff on clients and per-IP rate limits on the API.

## Supply chain and operations

- No telemetry, no phone-home: deployed software never contacts
  frp.hk or any third party. (Downloads are manual/scripted from
  GitHub Releases by the operator.)
- Release artifacts ship SHA-256 checksum files; minisign signatures
  are generated when signing keys are configured in CI, and the
  release notes say so honestly when they are not.
- Dependency policy: minimal, Apache/BSD/MIT-licensed only, pinned via
  go.sum, reviewed in NOTICE. `golang.org/x/crypto` provides argon2id;
  `crypto/ed25519`, `crypto/tls` and `crypto/ecdsa` are stdlib.

## Planned (not implemented — do not assume)

- End-to-end encryption between visitor and provider devices.
- Mesh virtual networks with per-network keys and revocation.
- ACME automatic HTTPS on the server front door.
- Client auto-update with signature verification.
- Per-device/aggregate bandwidth quotas and fair scheduling.
- Formal protocol fuzzing in CI (manual malformed-frame tests exist).

## Known limitations in v0.1-alpha

- The console over plain HTTP is protected against CSRF and replay of
  credentials, but passwords/tokens on that hop are only as safe as
  the network path; prefer TLS termination or SSH tunnels for remote
  administration.
- STCP relay traffic is visible to the server (see private-access.md).
- The threat model assumes a single trusted administrator; multi-user
  member roles are not implemented yet.
