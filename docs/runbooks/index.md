# Runbooks

A runbook says what to do when an alert fires. Every alert links to one through its `runbook_url`
annotation, and CI rejects an alert whose link has no page here (`make alerts-check`). An alert
without a runbook wakes someone up with nothing to act on.

| Alert | Runbook |
|---|---|
| `HTTPServerErrorRatioHigh` | [HTTP server errors](http-server-errors.md) |
| `HTTPLatencyHigh` | [HTTP latency](http-latency.md) |
| `ConsumerFailureRatioHigh` | [Consumer failures](consumer-failures.md) |
| `ConsumerGaveUpOnEvent` | [Consumer gave up on an event](consumer-gave-up-on-event.md) |
| `OrdersOutboxOldestEntryTooOld` | [Orders outbox: oldest entry too old](orders-outbox-oldest-entry-too-old.md) |
| `DispatchUnassignedOrderTooOld` | [Dispatch: an accepted order has waited over 10 minutes for a courier](dispatch-unassigned-order-too-old.md) |
| `DispatchFirstOfferBudgetBurn` | [Dispatch: first offers are too slow](dispatch-first-offer-budget-burn.md) |
| `DispatchOutboxOldestEntryTooOld` | [Dispatch outbox: oldest entry too old](dispatch-outbox-oldest-entry-too-old.md) |
| `ServiceDown` | [Service down](service-down.md) |
| `TemplateHTTPAvailabilityBudgetBurn` (and every SLO burn alert) | [SLO error budget burn](slo-error-budget-burn.md) |

To add one, follow [How to write a runbook](template.md).

## Where alerts and dashboards live

| What | Where |
|---|---|
| Alert rules | `platform/alerts/rules/`, with `promtool` unit tests in `platform/alerts/tests/` |
| SLO specs | `platform/alerts/slo/`, turned into rules by [Sloth](https://sloth.dev) (`make alerts-generate`) |
| Dashboards | `platform/observability/` (Go, Grafana Foundation SDK), generated with `make dashboards` |
| Service RED dashboard (lite) | <http://localhost:3000/d/recadia-service-red> after `make up` |
| Dispatch dashboard (lite) | <http://localhost:3000/d/recadia-dispatch> after `make up` |

Rules in `platform/alerts/rules/` aggregate by `job`, the OpenTelemetry service name, so one rule
covers every service built from the template.
