# See every service's health from day one, and never ship an alert without a runbook
labels: built-by:hand, epic:E1
---
### In plain words
When something goes wrong for customers, the first question is "where?", and the second is "what do
I do now?". Every service should answer the first from the moment it exists, and every alarm should
come with written instructions. Otherwise people, and agents, wake up to alarms nobody can act on.

### Problem
The template emits telemetry, but there are no dashboards, no alert rules and no rules about alerts.

### Objective
There are three pieces, all checked in CI:
- a dashboard-as-code RED dashboard that works for any service built from the template;
- alert rules as code with unit tests;
- a check that rejects alerts without a runbook.

### Acceptance criteria
- [ ] A RED dashboard (rate, errors, duration per endpoint and per consumer) is generated from code and
      provisioned into the lite Grafana.
      Evidence: `make evidence AC=m0-dashboard-provisioned` (Grafana API lists it)
- [ ] Alert rules live in `platform/alerts/` with `promtool test rules` in CI.
      Evidence: `make evidence AC=m0-promtool`
- [ ] CI fails an alert without a `runbook_url` annotation pointing to an existing page in `docs/`,
      and fails rules that use `or vector(0)`.
      Evidence: fixtures that must fail
- [ ] One example SLO generated with Sloth for the template's HTTP availability.
- [ ] Runbook template page in `docs/` (Diátaxis how-to).

### Out of scope
Alertmanager routing to GitHub issues (M4). Mimir.
