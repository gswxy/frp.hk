# Engineering Guidelines

These guidelines apply to all contributors and to AI-assisted development
on this repository. They keep the codebase honest, auditable, and
maintainable as a public open-source project.

## Commits

- Only English, Conventional Commits style: `feat(scope): summary`,
  `fix`, `perf`, `refactor`, `test`, `docs`, `build`, `ci`, `chore`.
- Each commit is a complete, verified, self-contained logical change.
- No "Update", "Fix bug", or vague messages. No AI conversation logs,
  internal task instructions, private server addresses, or personal
  information in commit messages or diffs.
- Never rewrite published history, delete release tags, or force-push
  shared branches.

## Secrets and privacy

- Never commit: real server addresses, credentials, API keys, TLS
  private keys, real device identities, user data, or personal
  environment details.
- Example configs use placeholder values only (`example.com`,
  `192.0.2.0/24` documentation ranges, `<your-token>`).
- Review the staged diff and run the secret scan before every commit.
- Deleted files remain in Git history: never commit secrets in the
  first place.

## Code

- Keep coupling low; avoid premature abstraction, dead code, and
  dependencies without a concrete benefit.
- Every goroutine, buffer, cache, and background task must have a
  bound and a lifecycle. No unbounded queues or uncancelable loops.
- Network operations need timeouts; errors must not be silently
  swallowed.
- Hot data-path code must not block on disk I/O, locks held long-term,
  or administrative work.
- Platform-specific code (`//go:build` constrained) must state its
  security boundary in a comment.
- Security-sensitive code (auth, protocol parsing, access control)
  requires careful review in every change.

## Status claims

- Documentation and UI may only claim what is implemented and tested.
- Distinguish: verified on real hardware / automated test passed /
  compiles only / experimental / not supported.
- Never publish invented performance numbers, test results, or
  platform support. Cross-compiling is not functional verification.
- Unfinished features are labeled as such (Alpha, Beta, RC), never
  released as a fake "stable".

## Testing

- Unit tests for protocol, auth, and config logic; end-to-end tests
  for real socket forwarding paths; cross-platform checks in CI.
- A feature without a test is not done.
