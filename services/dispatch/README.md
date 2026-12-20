# dispatch

Offers each accepted order to the nearest free courier (team: Logistics). It moves on to the next
courier when an offer is rejected or expires, never asks the same courier twice about an order, never
lets a courier hold two orders, and announces the assignment once a courier accepts. Created from the
[service template](../../platform/template/service) and [recorded in ADR 0015](../../docs/adr/0015-dispatch-service.md).

```
accepted ──▶ waiting ──▶ offered ──▶ assigned ──▶ closed (delivered or cancelled)
               ▲             │
               └─ rejected or expired
```

## How it works

1. `orders.order.accepted.v1` (NATS, stream `ORDERS`) puts the order in `waiting`. `delivered` and
   `cancelled` close it, withdrawing an open offer and freeing the courier.
2. Every 500 ms a loop takes the due orders (`FOR UPDATE SKIP LOCKED`, so replicas never share one), asks
   `courier-location` for couriers within 3 km (fresh positions, nearest first) and offers to the first
   that is free and was not asked about this order. The offer is written with its event in one
   transaction.
3. The courier answers over HTTP. Accepting assigns the order; rejecting, or not answering within
   `OFFER_TTL`, puts it back to `waiting` and the next courier is asked at once. With nobody to ask, the
   order is searched again every 2 s.

The rules are enforced by the schema, not by callers: the primary key of `courier_holds` is the
courier (one open offer or assignment each), `offers` is unique per (order, courier), and
`dispatch_orders` is unique per order. See the ADR.

## API

| Request | |
|---|---|
| `POST /v1/offers/{id}/response` | Body: `{"courier_id": "...", "response": "accept" \| "reject"}`. `200` and the offer; `409` when it is no longer open (answered, expired or withdrawn); `404` when it does not exist **or was made to another courier**; `400` for a bad body |

There is no courier authentication yet (E8): `courier_id` is a claim, so keep the service on the internal
network until then.

## Events

Published through the outbox on NATS JetStream (stream `DISPATCH`), JSON, subject = type, envelope as
in `orders`:

| Event | Meaning | Payload |
|---|---|---|
| `dispatch.offer.created.v1` | A courier was asked | `order_id`, `courier_id`, `offer_id`, `city`, `pickup`, `expires_at` |
| `dispatch.order.assigned.v1` | A courier accepted | `order_id`, `courier_id`, `offer_id`, `city`, `pickup` |

## What it reports

| Metric (Prometheus name) | |
|---|---|
| `dispatch_first_offer_total{result="within"\|"late"}` | Per order, once: the first offer came within 30 s of the shop accepting, or later, or 30 s passed with no offer (an order nobody can take counts late). The SLI of the SLO |
| `dispatch_unassigned_order_oldest_age_seconds{city}` | How long the oldest accepted order without an assigned courier has waited; 0 for a city with none; absent when MySQL cannot be read |
| `dispatch_outbox_oldest_pending_age_seconds` | Age of the oldest unannounced offer or assignment |

| Alert | Fires when | Runbook |
|---|---|---|
| `DispatchFirstOfferBudgetBurn` | The 30-day budget of the SLO ([99% within 30 s](../../docs/company/targets.md)) burns too fast (page and ticket) | [first offers too slow](../../docs/runbooks/dispatch-first-offer-budget-burn.md) |
| `DispatchUnassignedOrderTooOld` | An order has waited over 10 minutes for 2 minutes, per city | [order waiting too long](../../docs/runbooks/dispatch-unassigned-order-too-old.md) |
| `DispatchOutboxOldestEntryTooOld` | The oldest unannounced entry is over 2 minutes old for 2 minutes | [outbox](../../docs/runbooks/dispatch-outbox-oldest-entry-too-old.md) |

The SLO is in `platform/alerts/slo/dispatch.sloth.yml` and the [Dispatch dashboard](http://localhost:3000/d/recadia-dispatch)
shows it, with the age of waiting orders.

## Layout

| Where | What it shows |
|---|---|
| `cmd/dispatch/` | Config from the environment, wiring, graceful shutdown (drain, then stop outside in) |
| `cmd/dispsim/` | The simulated city for the acceptance evidence: couriers, shops, the answers to offers; it judges dispatch from the bus |
| `internal/domain/` | Orders, offers, the rules' vocabulary and the events; no I/O |
| `internal/ports/` | The interfaces the use cases need |
| `internal/app/` | The dispatch loop, the event handler, the courier's answer, the outbox relay |
| `adapters/mysql/` | The store: the constraints above, row lock per order, deadlock retry, outbox |
| `adapters/natsbus/` | JetStream publisher and a durable consumer of order events that retries, or drops what can never succeed |
| `adapters/courierlocation/` | Outbound HTTP to `courier-location`: timeout, permanent/transient errors, backoff with jitter, `Retry-After`, retry budget, and a fake |
| `adapters/httpapi/`, `grpcapi/` | HTTP API, liveness and readiness, gRPC health; both instrumented with OpenTelemetry |
| `adapters/telemetry/` | Traces and metrics over OTLP, JSON logs carrying `trace_id` |
| `migrations/` | Atlas versioned migrations, linted in CI (`make migrate-lint`); `lite-database` names its own database in the lite profile |

## Run it against the lite profile

`make up` runs it with `orders` and `courier-location`, on <http://127.0.0.1:8082> (`DISPATCH_HTTP_PORT`).
To run it from source:

```bash
make up
cd services/dispatch
MYSQL_DSN='root:recadia-local@tcp(127.0.0.1:3306)/recadia_dispatch' \
COURIER_LOCATION_URL=http://127.0.0.1:8081 \
OTEL_EXPORTER_OTLP_ENDPOINT=http://127.0.0.1:4317 OTEL_EXPORTER_OTLP_INSECURE=true \
go run ./cmd/dispatch
```

(`make up` already runs a dispatch on the same ports and the same order events: stop it first with
`docker compose -f platform/lite/compose.yaml --profile services stop dispatch`.)

| Variable | Default | |
|---|---|---|
| `MYSQL_DSN` | required | |
| `HTTP_ADDR`, `GRPC_ADDR` | `:8080`, `:9090` | |
| `NATS_URL` | `nats://127.0.0.1:4222` | |
| `COURIER_LOCATION_URL`, `COURIER_LOCATION_TIMEOUT` | `http://127.0.0.1:8081`, `2s` | |
| `OFFER_TTL` | `20s` | How long a courier has to answer |
| `RETRY_INTERVAL` | `2s` | How soon an order with nobody to ask is searched again |
| `TICK_INTERVAL` | `500ms` | How often the loop looks for work |
| `FIRST_OFFER_TARGET` | `30s` | The target of the SLO |
| `SEARCH_RADIUS_M` | `3000` | How far from the pickup couriers are looked for |
| `ORDERS_CONSUMER`, `ORDERS_NEW_ONLY` | `dispatch-orders`, `false` | The durable consumer of order events, and whether a new one starts at the end of the stream. For tests that run beside another dispatch: two with the same consumer share the events |
| `SHUTDOWN_TIMEOUT`, `DRAIN_DELAY` | `25s`, `5s` | Readiness fails for `DRAIN_DELAY` before servers stop |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | unset | Setting it (or `OTEL_EXPORT=true`) enables export |
| `LOG_LEVEL`, `VERSION` | `info`, `dev` | |

## Known limits

- Offers are never deleted: retention and erasure of dispatch history (pseudonymous courier references)
  are not designed yet.
- An order whose nearby couriers were all asked stays waiting until a new courier appears or a person
  steps in; the 10-minute alert is what calls them.
- Distance is as the crow flies; scoring beyond distance and batching are out of scope.
- No courier authentication until E8.

## Tests

`go test -short ./...` runs everything that needs no infrastructure. Without `-short`, the use-case
tests (`internal/app`) run against a real MySQL started with testcontainers, because the rules that
matter under concurrency are constraints of the schema; they skip when Docker is missing locally and
fail when it is missing in CI. The acceptance evidence is `make evidence AC=m1-dispatch-<name>`; the
simulator runs the services against the lite profile and judges them from the event bus.
