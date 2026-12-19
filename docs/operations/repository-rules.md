# Repository rules

How code reaches `main`, and the checks that guard it.

## The `main` ruleset

| Rule | Why |
|---|---|
| Changes only through pull requests | Every change is reviewable and classified by risk |
| Required checks: `changes` and `go` (workflow `go`) | Nothing merges with failing lint, architecture checks or tests. `go` is skipped, which counts as passing, when no Go-related file changed, so docs-only PRs are not blocked |
| No force pushes, no deletion | History is the audit trail |
| Linear history (squash or rebase) | One commit per change keeps reverts simple |
| Approvals required: 0 for now | There is a single maintainer, and GitHub does not let authors approve their own PRs. Review still happens per [risk tier](../playbook/risk-tiers.md). Raised when agents have their own identities (M2) |

The ruleset is kept as code in `platform/github/ruleset-main.json`. Applying it needs a token with
the repository **Administration: write** permission:

```bash
gh api -X POST repos/{owner}/{repo}/rulesets --input platform/github/ruleset-main.json
```

To change it later, update the JSON in a PR first, then apply it with
`PUT repos/{owner}/{repo}/rulesets/<id>`.

## Checks that run on every Go change

| Check | What it enforces | Run locally |
|---|---|---|
| golangci-lint (pinned version, shared `.golangci.yml`) | Correctness and style, including `noctx`, `bodyclose`, `errorlint` and `gosec` | `make lint` |
| `httptimeout` (our analyzer, `tools/httptimeout`) | No outbound `http.Client` without `Timeout`; no `http.DefaultClient`, `http.Get` or `http.Post` | `make lint` |
| go-arch-lint (`platform/archlint/go-arch-lint.yml`) | Hexagonal layering: `domain` depends on nothing; `app` only on `domain` and `ports`; adapters never imported inward | `make arch` |
| Tests with the race detector | Behaviour | `make test` |
| Guardrail self-tests | The two rules above still fail their bad fixtures, so a rule cannot silently stop working | `make evidence AC=m0-lint-timeout-rule`, `make evidence AC=m0-arch-lint` |

## Dependency updates

Renovate (`renovate.json`) opens grouped minor and patch updates once a week. It only proposes
versions that have been public for **7 days**, pins GitHub Actions to commit SHAs, and waits for
approval on the dependency dashboard before any major update. It needs the Renovate GitHub App
installed on the repository.
