# HTTP latency

**Alert:** `HTTPLatencyHigh` · **Severity:** ticket · **Owner:** the team that owns the `job`

## What it means

For fifteen minutes, 1% of a service's requests have taken longer than one second, with at least one
request every five seconds. Customers wait, apps time out and retry, and the retries add load.

## Is it real?

1. On the [Service RED dashboard](http://localhost:3000/d/recadia-service-red), **Duration p99**
   shows which routes are slow.
2. In Grafana Explore:

    ```promql
    histogram_quantile(0.99, sum by (le, http_route) (rate(http_server_request_duration_seconds_bucket{job="<job>"}[5m])))
    ```

3. One slow route used by a batch job may be expected. Check who calls it before acting.

## Mitigate first

1. If it started with a deploy, roll back.
2. If the database is the bottleneck, look for a long-running query or a lock and stop the batch
   job that started it.
3. If traffic doubled, scale out the service.

## Find the cause

Open the slowest traces in Tempo: the longest span shows whether the time goes to the database, a
provider call or the service itself.

## Escalate

If a provider is slow, follow the provider's status page and tell the owning team.

## Afterwards

If the latency was caused by a missing timeout or an unbounded query, open an issue to fix it.
