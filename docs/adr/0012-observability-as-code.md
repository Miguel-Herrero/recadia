# 0012. Dashboards, alerts and SLOs as code, checked in CI

**Context.** An alert is only useful if it fires when it should, stays quiet when it should not,
and tells the person it wakes what to do. A dashboard is only useful if its queries match the
metric names the services really emit. Dashboards and alerts edited by hand in a UI drift from both,
and nobody notices until an incident.

**Decision.**

- **Dashboards** are Go code with the Grafana Foundation SDK (`platform/observability`). The
  generated JSON is committed, because the lite Grafana provisions it from files, and a test fails
  when it is stale. One RED dashboard serves every service through a `job` variable.
- **Alert rules** live in `platform/alerts/rules/` and aggregate by `job`, so one rule covers every
  service built from the template. `promtool test rules` proves each alert fires on a bad scenario
  and stays quiet on a healthy one.
- **SLOs** are Sloth specs in `platform/alerts/slo/`. Sloth generates the multi-window burn-rate
  rules; CI fails when the committed rules differ from what the spec generates.
- **Every alert has a runbook** in `docs/runbooks/`. A small lint (`tools/alertlint`) fails an alert
  whose `runbook_url` has no page, and any rule that uses `or vector(0)`, which reports a healthy 0
  when a service sends nothing. When an empty error count must read as 0, the rule uses
  `or (total * 0)`, which is 0 only while there is traffic.
- promtool and Sloth are downloaded at pinned versions, checked against checksums recorded in the
  repository, like Atlas.

**Consequences.**

- The consumer metrics had to be added to the template (`messaging.process.duration`, with
  `error.type` for the outcome), because the HTTP instrumentation did not cover them.
- The SDK marks the classic dashboard model as deprecated in favour of v2, but Grafana provisions v2
  from files only behind feature toggles. The dashboard stays on the classic model until that
  changes.
- The lite Prometheus loads every file in `platform/alerts/rules/` (`platform/lite/prometheus.yaml`,
  evaluated every 15 s), and `make up` fails on an invalid rule. Routing came later: the lite
  profile has an Alertmanager that mails Mailpit (`docs/operations/local-platform.md`).
- Renovate does not see the promtool and Sloth binaries; updating them means new checksums in
  `scripts/tools/`.
