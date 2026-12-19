# Agents

Each agent is a contract, independent of the model or harness that runs it
([ADR 0003](../docs/adr/0003-model-agnostic-agents.md)). Agents are defined in milestone M2.

```
agents/<name>/
  instructions.md   what it does; links to docs/ instead of copying them
  agent.yaml        trigger (labels/events), allowed tools, permissions, default model, budget
  evals/            cases and expected outcomes; re-run on any change here (always risk:high)
```

Planned agents: `builder`, `reviewer-<concern>` (shadow first), `auditor` (blind evidence re-run),
`triage`, `fixer` and `learner`.

Every run records `model` and `harness`. No agent output carries AI attribution.
