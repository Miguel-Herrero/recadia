# Definition of Done

There are two layers, and issues only write the second one.

1. **This page: the global Definition of Done.** It applies to every pull request, whoever wrote it.
   Issues do not repeat it.
2. **The issue's acceptance criteria.** They are specific to the problem, and each one carries the
   command that proves it (see [Evidence](evidence.md)).

Wherever possible an item below is checked by CI, and CI is then the rule. Items marked *(review)*
are what a reviewer, human or agent, looks for.

## Every change

- [ ] CI is green: build, `golangci-lint`, `go-arch-lint`, unit tests, race detector.
- [ ] Tests cover the behaviour that changed, including the failure path. A bug fix has a test that
      fails without the fix.
- [ ] No secrets, no `TODO` without an issue link, no dead code. *(review)*
- [ ] The change does one thing. Unrelated refactors go in another PR. *(review)*
- [ ] Docs updated where behaviour, configuration or operations changed (runbook, ADR, service README).
- [ ] The PR description says what changed, why, how it was verified and its risk tier.
- [ ] Anything not verified is listed under **Not verified**, and every item ends with where it
      goes: `→ #123` (an issue tracks it), `→ ADR 0013` or `→ docs/<path>.md` (a recorded limit),
      or `→ accepted` (the reviewer accepts it as it is; whoever did the work only proposes it, and
      the runner rewrites an agent's `→ accepted` into a proposal). A PR is not merged with an item that
      goes nowhere; `scripts/not-verified-check.sh` checks it on every PR (shadow mode for now).

## When the change touches…

| Area | Also required |
|---|---|
| A service's runtime behaviour | Metrics or traces that would show it failing; a post-deploy prediction (what should move, what must not) |
| An outbound client | Timeout, retry policy with budget, permanent/transient error classification, a fake for tests |
| Data schema | Migration with Atlas lint and dry run green; backward-compatible with the running version (expand/contract); personal-data annotations |
| A queue or event | Idempotent consumer; dead-letter path; alert on oldest-item age; schema in the registry, Buf checks green |
| An alert or SLO | `promtool` tests; runbook linked; no `or vector(0)` |
| Money, ledger or invoicing | Invariant tests (no double charge, ledger balances, gap-free numbering); high risk tier |
| Personal data | Declared, redacted in logs, covered by erasure |
| Edge or rate limits | Behaviour under limit tested (429 with `Retry-After`); shadow mode before enforcing |
| Kubernetes manifests | Resource requests and limits, PDB, readiness probe, passes Kyverno policies |
| Agent instructions or permissions | High risk tier; eval set re-run, results in the PR |
| Dependencies | A new dependency is justified in the PR (why, alternatives, maintainer health); Actions pinned by SHA; lockfile updated; no install scripts unless allow-listed |
| Public API used by mobile apps | Backward compatible with every supported app version, or a new version plus a deprecation plan |
| Any endpoint returning a resource | Ownership check (no IDOR) and a test proving another user gets 403/404 |
| Business-volume alerts | Calendar-aware expectation; tested against a holiday and a DST day |

## Architecture

Follows [Architecture principles](../architecture/principles.md). A deliberate deviation needs an
ADR in `docs/adr/`. An undocumented deviation is a defect.
