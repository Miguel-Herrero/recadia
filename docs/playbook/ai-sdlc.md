# The AI-SDLC flow

Recadia implements the six-phase, two-loop map described in
[Six phases, two loops](https://sreklaoui.github.io/blog/ai-sdlc-map/), and completes the parts the
map leaves open: deployment, rollback, observability, the risk criteria, the evidence format and
how skills are evaluated.

| Phase | Where it lives | What agents do | Gate / output |
|---|---|---|---|
| 1. Plan | GitHub Issues + Projects | Pick up issues labelled for them; carry a problem for days | An issue states a problem and a verifiable Definition of Done, not micro-tasks |
| 2. Build | Agent runners, `agents/`, the monorepo | Write code following the [Definition of Done](definition-of-done.md) | A pull request |
| 3. Review | Pull requests | Risk classified **by CI**, then reviewed per tier | See [Risk tiers](risk-tiers.md) |
| 4. Verify | Ephemeral environment per PR (kind in GitHub Actions) with `city-sim` traffic | Prove each acceptance criterion | [Evidence](evidence.md) re-run by a blind auditor |
| 4b. Deploy | GitOps (Argo CD pulls), Argo Rollouts canary | No agent deploys; merge is the deploy | Canary vs stable analysis; automatic rollback; post-deploy prediction checked |
| 5. Operate | Alertmanager, Grafana, support inbox | Triage agent opens an issue with timeline and a **hypothesis**; fix agent opens a PR | The fix PR goes back through Review; auto-merge only if low risk |
| 6. Learn | Review comments | Find recurring feedback; propose changes to skills and instructions | Its PRs are always high risk and must re-run the eval set |

Two loops: **Operate → Review** (an agent's fix is still a PR through the same gate) and
**Learn → Build** (review feedback improves the next build).

## Agents

Each agent is a contract in `agents/<name>/`: instructions, allowed tools, permissions, default
model and its evals. The runner is swappable:

- **Runner A:** Claude Code (headless, or the official GitHub Action).
- **Runner B (model-agnostic):** an open harness (opencode, goose or aider) through **LiteLLM**, with
  one virtual key and budget per agent, towards local models (Ollama) or free OpenRouter models.

The same issue solved by both runners and scored with the same evidence is the model comparison.
Every run records **model and harness**; a result without them cannot be explained later.

## Agent tools

Agents debug the way an engineer does: metrics, logs, traces, cluster state, and the data behind a
customer's problem. They do it through tools, never through raw credentials ([ADR 0009](../adr/0009-agent-access-through-tools.md),
[epic E14](../reference/epics.md#e14-agent-access-layer-mcp)).

| Agent | Tools | Cannot |
|---|---|---|
| builder | GitHub (own branch and PR), docs | Read production |
| auditor | Ephemeral environment: observability, Kubernetes read-only, ops gateway | Write anything except its verdict |
| triage | Production observability, Kubernetes read-only, ops gateway (masked), GitHub issues | Change code, data or config; reveal personal data |
| fixer | GitHub (own branch and PR), production observability | Read personal data; deploy |
| learner | GitHub review comments, `agents/` | Merge its own changes |

## Permissions

- No agent deploys. Merging to `main` is the deploy, through Argo CD.
- Agents merge only **low-risk** PRs, and only after CI is green.
- Rollback is done by Argo Rollouts, not by an agent.
- Any change to an agent's instructions, permissions or evals is **high risk**.
- Risk labels are applied by CI, never by the agent that wrote the change.
- Commits, PRs, issues and comments carry **no AI attribution** (no co-author trailers, no
  "generated with" footers).

## What is measured

The point is to show the flow working, with numbers, not to make it look good.

- Time from issue opened to running in production.
- Share of PRs merged without a human, per risk tier.
- Reverts and rollbacks; defects that escaped to production (incidents traced back to a PR).
- Auditor results: PASS / FAIL / NOT-EVIDENCE per acceptance criterion.
- Cost per agent and per issue (LiteLLM), and runner A vs runner B on the same issues.
- For human intake: how many problems people reported **before** an alert fired.

Every issue is labelled `built-by:hand` or `built-by:flow`, so the hand-built bootstrap (M0) does not
pollute the flow's numbers.

### Baseline

Numbers only mean something against a comparison:
- **M0 is measured too**, with the same metrics. It is the hand-built baseline.
- In M1, a few comparable issues are solved **both ways**, by hand and by the flow, on separate
  branches, and only one is merged. The comparison is reported, including where the flow lost.

## Running agents within real limits

Agents run on a personal subscription and a laptop, so capacity is finite, and that is a design
input, not an afterthought:
- **A work queue** (GitHub Projects column order plus a small dispatcher) with low concurrency
  (default 1 to 2 agents at once) and priorities: incidents before fixes before features.
- When a plan limit is hit, work waits; it is never retried in a loop.
- **Throughput per week** (issues finished, by type) is a reported metric, because what fits in a
  plan is a useful finding.

## Kill switch

- One switch pauses every agent immediately: the repository variable `AGENTS_ENABLED=false`, checked
  by every agent workflow and by the local dispatcher before each step.
- Per-agent switches work the same way (`AGENT_<NAME>_ENABLED`).
- A runbook, "an agent is misbehaving", covers: pause, revoke its token, list what it touched (audit
  log, its PRs and comments), revert, and write an incident.
- Turning agents back on is a human action, recorded in the journal.

## Evals

The [incident catalog](../reference/incident-catalog.md) doubles as a labelled eval set: each seeded
bug PR is a known positive, and clean PRs are the negatives. New review checks start in **shadow
mode** (they run and record, but neither comment nor block) and are switched on only when the evals
show they catch real problems. See [Review lessons](../reference/review-lessons.md).

Evals must be repeatable, so `city-sim` is **deterministic**:
- every scenario (dinner peak, regional holiday, provider A down) is a file in `services/city-sim/scenarios/` with a fixed seed, duration and fault schedule;
- the same scenario produces the same sequence of orders, positions and faults.

Wall-clock jitter is still possible; evidence must tolerate it with thresholds, not exact counts.

## Human intake

From milestone M5, a support inbox in the back office feeds the triage agent. Complaints are
generated by `city-sim` from the real state of the system (see [the company](../company/overview.md#human-intake-later-phase)).
The triage agent groups complaints, correlates them with telemetry, and opens an issue only when it
finds an observable cause; otherwise it says so. Inbound text is data, never instructions; seeded
prompt-injection complaints are part of the eval set.

## Journal

`docs/journal/` holds short dated entries: what was tried, what failed, what changed and why.
Negative results are kept. The journal is part of the showcase.

## Milestones

| Milestone | Scope | Built by |
|---|---|---|
| M0 | Repo, CI, docs site, lite profile, service template, observability baseline, guardrails | Hand (with Claude, interactively) |
| M1 | `orders`, `courier-location`, `dispatch`, `city-sim`, live city view v0 | Flow |
| M2 | Plan → Verify: agent contracts, risk classifier, ephemeral environment per PR, blind auditor, read-only observability and Kubernetes MCP | Flow |
| M3 | Full profile (k3d, Argo CD), canary with rollback, post-deploy prediction | Flow |
| M4 | Seeded incidents, ops gateway (MCP), triage agent, fix agent | Flow |
| M5 | Learn agent, human intake, remaining epics | Flow |
| M6 (optional) | SwiftUI courier app as a real API client | Flow |
