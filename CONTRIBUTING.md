# Contributing to FRP.HK

Thanks for your interest in contributing. This project is an independent
open-source network engine; contributions are welcome under the
Apache-2.0 license.

## Ground rules

1. **English, Conventional Commits.** `feat(scope): summary` style.
   Every commit is a complete, verified logical change.
2. **No secrets, ever.** No real server addresses, credentials, keys or
   personal data — not in code, not in tests, not in issues. Example
   configs use `example.com` and documentation IP ranges only.
3. **Honest claims only.** Documentation may state only what is
   implemented and tested. Distinguish verified-on-hardware / automated
   tests / compiles-only / experimental. Never invent benchmarks.
4. **Bounded resources.** Every goroutine, buffer, cache and background
   task needs a bound and a lifecycle. Network operations need timeouts.
   The forwarding hot path must not block on disk or locks.
5. **Tests accompany changes.** Bug fixes come with a regression test;
   features come with unit or end-to-end coverage.

## Development

```sh
make build        # build server + client into bin/
make test         # unit + e2e tests (real sockets on localhost)
make test-race    # race detector
make console      # build the embedded web console (needs Node.js 18+)
make release      # cross-compile all release targets
```

The end-to-end suite runs a full server + two clients in one process and
pushes real TCP/UDP/HTTP traffic through it. Use `go test ./test/e2e/ -v`
to watch it.

Linux (amd64/arm64) is the best-tested path today. Contributions for
macOS, BSD and Windows verification are very welcome — with the honest
status labels updated in docs/platforms.md.

## Pull requests

- Keep the change focused; explain the *why* in the description.
- CI runs formatting, vet, unit/e2e tests, race detector, cross builds
  and the console build. All green is expected before review.
- New dependencies need justification: license compatibility (Apache-2.0
  friendly), maintenance status, and why the standard library cannot do
  it. Update NOTICE and licenses/ as needed.
- Security-sensitive areas (protocol parsing, auth, access control)
  get extra scrutiny; explain the threat model in the PR.

## Reporting security issues

See SECURITY.md. Please use the private reporting channel.
