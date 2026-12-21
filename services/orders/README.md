# orders

Owns orders and their state (team: Logistics). An order only moves forward, and every change is
announced exactly once as an event. Created from the [service template](../../platform/template/service)
and [recorded in ADR 0013](../../docs/adr/0013-orders-service.md).

```
placed → accepted → preparing → picked_up → delivered
   └──────────┴──────────┴──────────┴──→ cancelled   (from any state before delivered)
```

## API

| Request | |
|---|---|
| `POST /v1/orders` with `Idempotency-Key` | Body: `shop_id`, `customer_id`, `city`, `pickup` and `dropoff` as `{lat, lng}`. `201` and the order; the same key and body again returns the same order with `200`; the same key with a different body is `422` and stores nothing |
| `GET /v1/orders/{id}` | The order, or `404` |
| `POST /v1/orders/{id}/transitions` | Body: `{"to": "<state>", "reason": "..."}`. `200` and the order; `409` when the move is not allowed (the order is unchanged); `400` for an unknown state or a missing reason; `404` |

Cancelling after pickup needs a `reason` and is recorded with cost (`cancelled_with_cost`). In M1
the simulator plays the shop and the courier and calls the transition API directly. Times are UTC.

## Events

Published on NATS JetStream (stream `ORDERS`) once per transition, JSON, subject = type:
`orders.order.placed.v1`, `…accepted.v1`, `…preparing.v1`, `…picked_up.v1`, `…delivered.v1`,
`…cancelled.v1`. Every payload carries `order_id`, `shop_id`, `customer_id`, `city`, `pickup`,
`dropoff` and `state`; a cancellation adds `reason` and `with_cost`. Consumers deduplicate by the
event id (the envelope's `id`).

The age of the oldest event still waiting in the outbox is the gauge
`orders_outbox_oldest_pending_age_seconds` (0 when none waits). The alert
`OrdersOutboxOldestEntryTooOld` fires when it stays over 2 minutes for 2 minutes
([runbook](../../docs/runbooks/orders-outbox-oldest-entry-too-old.md)).

| Where | What it shows |
|---|---|
| `cmd/orders/` | Config from the environment, wiring, graceful shutdown (drain, then stop outside in) |
| `internal/domain/` | `Order`, the state rules, the events; no I/O |
| `internal/ports/` | The interfaces the use cases need |
| `internal/app/` | Use cases and the outbox relay; tested with in-memory fakes, no infrastructure |
| `adapters/mysql/` | Orders (row lock per transition, unique idempotency key) and the outbox (`FOR UPDATE SKIP LOCKED`) |
| `adapters/natsbus/` | JetStream publisher, deduplicated by event id |
| `adapters/httpapi/`, `grpcapi/` | HTTP API, liveness and readiness, gRPC health; both instrumented with OpenTelemetry |
| `adapters/telemetry/` | Traces and metrics over OTLP; JSON logs carrying `trace_id` |
| `migrations/` | Atlas versioned migrations, linted in CI (`make migrate-lint`) |

## Run it against the lite profile

```bash
make up
bin/atlas-v1.4.0 migrate apply --dir file://services/orders/migrations \
  --url "mysql://root:recadia-local@127.0.0.1:3306/recadia"
cd services/orders
MYSQL_DSN='root:recadia-local@tcp(127.0.0.1:3306)/recadia' \
OTEL_EXPORTER_OTLP_ENDPOINT=http://127.0.0.1:4317 OTEL_EXPORTER_OTLP_INSECURE=true \
go run ./cmd/orders
```

| Variable | Default | |
|---|---|---|
| `MYSQL_DSN` | required | |
| `HTTP_ADDR`, `GRPC_ADDR` | `:8080`, `:9090` | |
| `NATS_URL` | `nats://127.0.0.1:4222` | |
| `RELAY_INTERVAL` | `1s` | How often the outbox is checked when the last batch was not full |
| `SHUTDOWN_TIMEOUT`, `DRAIN_DELAY` | `25s`, `5s` | Readiness fails for `DRAIN_DELAY` before servers stop |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | unset | Setting it (or `OTEL_EXPORT=true`) enables export |
| `LOG_LEVEL`, `VERSION` | `info`, `dev` | |

## Canary releases and the test fault

In the full profile `orders` is released as a canary ([ADR 0022](../../docs/adr/0022-canary-releases-with-argo-rollouts.md)).
To prove the rollback there is a **test image** built with `--build-arg GO_TAGS=faultinject`: it fails
30% of placing and reading orders with a 500 (`FAULT_ERROR_RATE`, 0 to 1, changes the share). Without
that build tag the code is not compiled in, and the variable does nothing. Never reference it in a manifest.

## Tests

`go test -short ./...` runs everything that needs no infrastructure. Without `-short`, adapter
tests start MySQL and NATS with testcontainers; they skip when Docker is missing locally and fail
when it is missing in CI. The acceptance evidence is `make evidence AC=m1-orders-<name>`.
