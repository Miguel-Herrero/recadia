# Repository foundations: one way to build, lint and test everything
labels: built-by:hand, epic:E3
---
### In plain words
Before anyone builds a feature, the project needs one agreed way to check that code is sound.
Without it, every change is judged by taste, and code written by agents drifts quickly. This sets the
rules that every later change will be measured against.

### Problem
The repository has docs but no build, lint or test tooling, and no CI. Nothing enforces the
architecture principles or the Definition of Done.

### Objective
Any change to any Go service is linted, architecture-checked, tested with the race detector and
reported in CI, and the same checks run locally with one command.

### Acceptance criteria
- [ ] `make lint` and `make test` run across all Go modules (Go workspace) and pass on an empty repo.
      Evidence: `make evidence AC=m0-make-targets`
- [ ] `golangci-lint` has a shared config; it fails on an outbound `http.Client` without a timeout
      (custom rule or `noctx` plus a check), proven by a fixture that must fail.
      Evidence: `make evidence AC=m0-lint-timeout-rule`
- [ ] `go-arch-lint` enforces the hexagonal layering from the architecture principles, proven by a
      fixture where `domain` imports an adapter and CI fails.
      Evidence: `make evidence AC=m0-arch-lint`
- [ ] GitHub Actions runs lint and test with path filters (a docs-only change does not run Go jobs).
      Evidence: link to two workflow runs (docs-only vs Go change)
- [ ] Renovate is configured (grouped minor/patch, weekly).
- [ ] The branch ruleset is documented in `docs/` (no direct push to `main`, green checks required).

### Out of scope
Container images (separate issue). Service code.
