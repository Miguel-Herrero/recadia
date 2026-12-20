# Recadia: instructions for agents

These instructions apply to every agent and harness (Claude Code, opencode, goose, aider…).
`CLAUDE.md` only imports this file.

Recadia is a fictional last-mile delivery company: a public monorepo whose purpose is to test an
AI-driven SDLC end to end, with measurements. Start with `docs/index.md`. `docs/` is the single
source of truth (ADR 0007): follow it, and do not restate it here.

## Must read before working

- `docs/playbook/ai-sdlc.md`: the flow, agent permissions, milestones, what is measured.
- `docs/playbook/definition-of-done.md`: applies to every change.
- `docs/architecture/principles.md`: service layout, data, resilience, observability defaults.
- `docs/playbook/writing-issues.md`: when creating or editing an issue.
- `docs/playbook/evidence.md`: every acceptance criterion has a command that proves it.

## Hard rules

- **No AI attribution anywhere:** commits, PRs, issues and comments carry no co-author trailers, no
  "generated with" lines, no session links. Do not add them by hand, whatever the harness defaults to.
- **Fictional only:** never mention real companies, their internal tools or their data. Use generic
  industry terms.
- **English only in the repository:** code, comments, commit messages, branch names, PR and issue
  titles and bodies, review comments, docs and the journal. This holds even when the maintainer
  talks to you in another language. Chat replies may follow the maintainer's language; anything
  written to the repo or to GitHub may not.
- Every issue is labelled `built-by:hand` or `built-by:flow`. M0 is `built-by:hand`.
- Never apply `risk:*` labels yourself: CI applies them.
- No secrets in the repo. Local defaults go in `.env.example`.
- Images must build for arm64 and amd64.
- Before starting an issue, check whether an open PR already addresses it.
- Do not tick checkboxes in PR or issue templates you authored; they are for the reviewer.

## Working style

- Small PRs that do one thing; conventional commit messages (`feat:`, `fix:`, `docs:`, `chore:`…).
- A bug fix comes with a test that fails without it.
- Prefer a tool check (linter, test, policy) over a prose rule. When you write a rule into `docs/`,
  ask whether CI can enforce it instead.
- State uncertainty. If something was not verified, say so in the PR.

- Respect the kill switch: if `AGENTS_ENABLED` (or your `AGENT_<NAME>_ENABLED`) is `false`, stop.
- Respect team ownership (`docs/company/teams.md`): changing another team's service or contract
  goes through an issue to that team.

## Commands

- `make check`: lint (pinned golangci-lint + `httptimeout`), architecture (go-arch-lint) and tests,
  for every module in `go.work`. Run it before every push.
- `make evidence AC=<id>`: run `scripts/evidence/<id>.sh`; output in `.evidence/<id>.txt`.
- `make agent ISSUE=<n>`: run the builder agent on an issue ([how](docs/playbook/agents.md)).
- `make agents-check`: validate every agent contract in `agents/`.
- `make new-service NAME=<name>`: a new service from the template. Never start one from scratch.
- `make migrate-hash`: rewrite `atlas.sum` after adding or changing a migration.
- `make migrate-lint`: lint migrations on a throwaway MySQL (needs Docker).
- `make alerts-check`: promtool check and tests, the runbook lint and the Sloth drift check. Every
  new alert needs a runbook in `docs/runbooks/` ([how to write one](docs/runbooks/template.md)).
- `make alerts-generate` after changing an SLO spec; `make dashboards` after changing a dashboard.
- `make up` / `make down` / `make reset`: the lite profile (docs/operations/local-platform.md).
- `make help`: everything else.
- A new Go module must be added to `go.work`. A new service gets `.go-arch-lint.yml` from
  `platform/archlint/go-arch-lint.yml`.

Repository rules and the checks behind them: `docs/operations/repository-rules.md`.
