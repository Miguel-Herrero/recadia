# 2026-12-19: Repository foundations (#1, #8)

Built by hand. What was learned:

- **A linter binary must match the Go toolchain.** A golangci-lint built with an older Go patch
  release could not read the standard library's export data and reported nothing but typecheck
  errors. Fix: `make tools` builds the pinned version with the local toolchain. Lesson for agents:
  "the linter fails on every file" is a tooling problem, not a code problem.
- **No existing linter checks HTTP timeouts.** `noctx` checks contexts, not timeouts. A 90-line
  `go/analysis` analyzer was cheaper than arguing about it in every review.
- **Guardrails need their own tests.** Each rule has a fixture that must fail, and CI checks that it
  still fails. A rule that silently stops firing is worse than no rule.
- **Workspaces and nested fixture modules do not mix.** go-arch-lint's type-checked scan failed for
  fixtures outside `go.work` until it ran with `GOWORK=off`. To be re-checked with real services (#4).
- **Required checks and path filters:** a job that always runs (`changes`) plus a skippable job
  (`go`) avoids PRs waiting forever on a check that never started. Verified with this docs-only PR.
