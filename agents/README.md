# Agents

Each agent is a contract, independent of the model or harness that runs it
([ADR 0003](../docs/adr/0003-model-agnostic-agents.md)). How to run one and what stops it:
[Running an agent](../docs/playbook/agents.md).

```
agents/<name>/
  agent.yaml        trigger, allowed tools, permissions, default model, budget (checked by make agents-check)
  instructions.md   what it does; links to docs/ instead of copying them
  evals/            cases and expected outcomes; re-run on any change here (always risk:high), from M2
agents/runners/     one adapter per harness
```

Agents today: `builder`, `auditor` (blind evidence re-run: `make agent AGENT=auditor PR=<n>`) and `triage`
(first account of a firing alert, read-only: `make triage ALERT=<name>`; its evals are the seeded incidents,
`make agent-evals AGENT=triage`).
Planned: `reviewer-<concern>` (shadow first), `fixer` and `learner`.

Every run records `model` and `harness`. No agent output carries AI attribution.
