# Writing issues

An issue describes a **problem and what done looks like**, the way a product person would. It does not
list micro-tasks for an agent to follow.

Order, always:

1. **In plain words.** Three to five sentences for someone who does not know the system: what is
   happening in the world (orders, couriers, money, deadlines), who it affects. No service names,
   no jargon. Never more confident than the body: if the cause is unknown, say so.
2. **Problem.** What is wrong or missing today, with the evidence for it.
3. **Objective.** What is true when this is done.
4. **Acceptance criteria.** Each one verifiable, each one with its evidence command
   ([Evidence](evidence.md)). The global [Definition of Done](definition-of-done.md) is implied; do not repeat it.
5. **Out of scope.** What this issue deliberately does not do.
6. **Notes.** Constraints, links, prior art. Long proofs (logs, queries) go in a collapsed
   `<details>` block whose summary states the conclusion.

Labels: `built-by:*`, an epic label, and the agent label if an agent should pick it up. Risk labels
belong to PRs and are applied by CI.

- The issue forms apply `built-by:flow`. Change it to `built-by:hand` if the work is done outside
  the flow, so it stays out of the flow's numbers.
- A daily check (`issue-labels` workflow) adds `needs:built-by` to open issues with neither label,
  and removes it once one is set. Issues opened by bots are left alone.

## Example

> **In plain words.** When dinner traffic peaks, some orders wait more than ten minutes before any
> courier is offered them, and nobody finds out until customers complain. We do not yet know
> whether couriers are missing or the offers are failing.

**Problem.** There is no signal for orders waiting without a courier; the only metric is the
number of orders created.

**Objective.** Support and on-call know within two minutes when orders are waiting too long for a
courier, and can see where in dispatch they are stuck.

**Acceptance criteria.**
- [ ] A metric exposes the age of the oldest unassigned order per city.
      Evidence: `make evidence AC=unassigned-age-metric`
- [ ] An alert fires when it exceeds 10 minutes for 2 minutes, with a runbook.
      Evidence: `make evidence AC=unassigned-age-alert` (promtool test + a city-sim scenario with no couriers)

**Out of scope.** Fixing why dispatch fails.
