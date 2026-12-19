# Kickoff

How to start Recadia on a fresh machine (Apple Silicon, 24 GB).

## 1. Tools

```bash
brew install gh go k3d kubectl helm jq yq pipx golangci-lint ariga/tap/atlas
```

```bash
pipx install mkdocs-material
```

A Docker runtime is also needed: OrbStack, Colima or Docker Desktop. Each is free for personal
use; check the current license terms. Give it about 12 GB of RAM for the full profile later.

## 2. Repository

Clone `github.com/Miguel-Herrero/recadia`, then authenticate `gh` (a fine-grained token scoped to this
repository is enough) and create labels, milestones and the M0 issues:

```bash
gh auth login
```

```bash
./scripts/bootstrap-github.sh
```

The script creates the labels, the milestones M0 to M6 and the M0 issues from `backlog/M0/`. It is
safe to re-run: existing labels are updated and existing issues are skipped by title.

## 3. First Claude Code session

Open Claude Code at the repo root. `CLAUDE.md` and `.claude/settings.json` load automatically
(no AI attribution in commits or PRs). Suggested first prompt:

> Read AGENTS.md, docs/index.md and every page it links to, then the open M0 issues
> (`gh issue list --milestone "M0 Bootstrap"`). Before writing any code, grill me on anything that is
> ambiguous or contradictory across the docs and the issues, and propose the order in which to do
> the M0 issues. Then work on the first one: a branch, small commits, a PR that follows the
> Definition of Done, with evidence commands. Do not merge; I review.

## 4. Order of work

1. M0 by hand, one issue per PR, each labelled `built-by:hand`.
2. At the end of M0, write the M1 issues from `docs/reference/epics.md` and the company overview,
   as problems and not tasks (`docs/playbook/writing-issues.md`).
3. M2 builds the flow itself (agent contracts, risk classifier, ephemeral environments, auditor).
   From then on, issues are worked by agents.

## 5. Ground rules for yourself

- Nothing from any real employer: no names, internal tools, data or numbers. The docs are already generic.
- Measure from M1 onwards. A flow without numbers is a demo.
