# 0004. Risk tiers applied by CI; agents never deploy

**Context.** Review is the bottleneck, and there is a single human.

**Decision.** Tiers as in [Risk tiers](../playbook/risk-tiers.md).
- **Medium:** the human reads the summary and the evidence.
- **High:** the human reads the full diff, plus an adversarial review by a different model.

Agent permissions:
- Agents merge only low-risk PRs.
- No agent deploys; merging is the deploy.
- Argo Rollouts owns rollback.
- Changes to agent instructions or permissions are always high risk.

**Consequences.**
- The classifier is a critical component; it starts in shadow mode and is backtested.
- Expect to revisit these permissions once there is data.
