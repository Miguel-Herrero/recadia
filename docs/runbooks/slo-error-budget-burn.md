# SLO error budget burn

**Alert:** `<Service>…BudgetBurn` (for example `TemplateHTTPAvailabilityBudgetBurn`) · **Severity:**
page or ticket · **Owner:** the team in the `owner` label

## What it means

A service promises a share of good requests over 30 days (its SLO). The error budget is the rest:
for 99.5%, 0.5% of requests may fail. This alert fires when the service is spending that budget fast
enough to run out before the 30 days end.

- **page**: at this rate the whole month's budget is gone in about two days (14.4 times the allowed
  rate over 1 hour) or five days (6 times over 6 hours). Customers are affected now.
- **ticket**: a slower leak (3 times over 1 day, or 1 time over 3 days). Fix it this week.

The SLO is defined in `platform/alerts/slo/<service>.sloth.yml`; the `sloth_slo` label names it.

## Is it real?

1. In Grafana Explore, the error ratio over the window that fired:

    ```promql
    slo:sli_error:ratio_rate1h{sloth_service="<service>", sloth_slo="<slo>"}
    ```

2. Compare with `slo:error_budget:ratio` (the allowed ratio). A value of 0 means traffic with no
   errors. No value at all means the service sends no traffic: that is a different problem.

## Mitigate first

Follow the runbook of the symptom behind the SLO. For HTTP availability that is
[HTTP server errors](http-server-errors.md).

## Find the cause

The SLO says how much, not why. Use the RED dashboard to find the failing route or consumer.

## Escalate

A page that is not mitigated within 30 minutes goes to the owning team's lead.

## Afterwards

If the budget is spent, the team prioritises reliability work over features until it recovers.
