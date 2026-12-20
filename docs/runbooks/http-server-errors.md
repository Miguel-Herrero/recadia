# HTTP server errors

**Alert:** `HTTPServerErrorRatioHigh` · **Severity:** ticket · **Owner:** the team that owns the `job`

## What it means

More than 5% of a service's HTTP requests have failed with a server error (5xx) for ten minutes.
Whoever calls that service (an app, a merchant, another service) is getting failures: orders not
placed, couriers not assigned, pages not loading.

## Is it real?

1. Open the [Service RED dashboard](http://localhost:3000/d/recadia-service-red) and pick the
   service in **Service**. The **5xx ratio** panel shows which routes fail.
2. In Grafana Explore:

    ```promql
    sum by (http_route, http_response_status_code) (rate(http_server_request_duration_seconds_count{job="<job>", http_response_status_code=~"5.."}[5m]))
    ```

3. A single route with very little traffic can reach 5% with a few errors. Check **Requests per
   second** before treating it as an outage.

## Mitigate first

1. If the service was deployed in the last hour, roll back to the previous image digest.
2. If one dependency is failing (database, queue, another service), check its readiness:
   `curl <service>/readyz` names the failing check.
3. If one client is sending bad traffic that causes 5xx, that is a bug to fix: invalid input must
   return 4xx, not 5xx.

## Find the cause

Open a failing request's trace in Tempo from the dashboard, then the logs with its `trace_id` in
Loki. The `error` field of the access log says what failed.

## Escalate

If rolling back does not help within 30 minutes, call the owning team of the failing dependency.

## Afterwards

Open an incident issue if customers were affected for more than a few minutes.
