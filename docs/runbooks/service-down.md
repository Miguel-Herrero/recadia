# Service down

**Alert:** `ServiceDown` · **Severity:** page · **Owner:** the team that owns the `job` named in the alert

## What it means

A service that should be running has sent no metrics for three minutes. Most likely it is stopped
or cannot be reached, so whatever it does for customers is not happening: for `orders`, nobody can
place or change an order. Its other alerts (errors, latency, queues) cannot fire while it is silent,
so this one is the only warning. Less likely, the service works but its metrics do not arrive.

## Is it real?

1. Open the [Service RED dashboard](http://localhost:3000/d/recadia-service-red?var-job=orders) with
   the `job` of the alert. Empty panels from a certain minute on match the alert.
2. In Grafana Explore, the query behind the alert:

    ```promql
    count_over_time(target_info{job="orders"}[3m])
    ```

   No data means silence. Then check if the service answers: `/readyz` through the edge or from a
   pod. If it answers but sends no metrics, it is a telemetry problem, not an outage; go to
   "Find the cause".
3. A deploy or restart can leave a gap, but one longer than three minutes is not normal. If a
   rollout is in progress and pods are becoming ready, wait for it; otherwise treat it as real.
4. If several services fire at once, suspect the shared path (collector, Prometheus, network)
   before the services.

## Mitigate first

1. Check the pods or containers of the service: are they running, restarting in a loop or
   unscheduled? `make up` locally shows the same with `docker compose ps`.
2. If it started with a deploy, roll back.
3. If it crashes at start, read its last logs: a missing setting, an unreachable database or a bad
   migration is the usual reason. Fix or revert that.
4. It worked when the dashboard shows data again and the alert resolves.

## Find the cause

- Logs of the service around the minute the metrics stopped.
- If the service is healthy but silent: the OpenTelemetry collector and the export settings of the
  service (`OTEL_EXPORTER_OTLP_ENDPOINT`).
- A service that was retired or renamed: remove or rename its line in
  `platform/alerts/rules/service-down.rules.yml`.

## Escalate

Page the owning team (the `team` label of the alert). If nobody answers in 10 minutes or several
services are down, call Platform.

## Afterwards

Open an incident issue if customers were affected. If the alert fired for a service that is meant
to be off, fix the list in `service-down.rules.yml`, not this runbook.
