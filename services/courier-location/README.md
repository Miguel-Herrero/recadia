# courier-location

Takes in couriers' positions, keeps the latest one per courier, answers "which couriers are near
this point?", and announces every new position as an event (team: Logistics). Created from the
[service template](../../platform/template/service) and
[recorded in ADR 0014](../../docs/adr/0014-courier-location-service.md).

A position is personal data. It is never written to a log, it stops counting after 30 seconds, and
it is deleted from storage within an hour (30 minutes by default).

## API

Phones send batches over HTTP: they reconnect often, a batch survives a bad connection, and
sending one twice changes nothing.

| Request | |
|---|---|
| `POST /v1/positions` | Body: `{"positions":[{"courier_id","lat","lng","recorded_at"}]}`, 1 to 500 positions, RFC 3339 times. `200` and `{"accepted":n,"stale":m}` once they can be queried. A position that is not newer than the stored one is `stale` and changes nothing. One invalid position (`400`) rejects the whole batch |
| `POST /v1/couriers/nearby` | Body: `{"lat","lng","radius_m","limit"}` (radius up to 50 km, limit 20 by default, 100 at most). `200` and `{"couriers":[{"courier_id","lat","lng","recorded_at","distance_m"}]}`, nearest first, only couriers whose last position the service received under 30 s ago. POST so that coordinates stay out of URLs, which proxies and traces record |

`lat` and `lng` are required and must lie within ±85.05112878° and ±180° (the range of the geographic
index). `recorded_at` is the phone's clock: it decides which position is newer and nothing else; when
a position stops counting and when it is deleted follow the service's clock (when it was
received). It may be at most 5 s ahead of the service. There is no authentication yet: courier login
is [E8](../../docs/reference/epics.md), and until then the service is for the internal network only.

## Events

Each position that becomes a courier's latest is published on NATS JetStream (stream
`COURIER_LOCATION`, in memory, kept 30 minutes), JSON, subject and type
`courier-location.position.recorded.v1`. The payload is `courier_id`, `lat`, `lng`, `recorded_at`.
The event id is `<courier_id>:<recorded_at in ms>`, so the bus drops a duplicate. Publishing never
waits for the bus: when it is slow the event is dropped and counted in
`courier_location_events_dropped_total{reason}`, and the stored position is unaffected.

## Metrics

| Metric | |
|---|---|
| `courier_location_positions_total{result="accepted\|stale"}` | Positions received. A rising share of `stale` means phones are resending or reordering |
| `courier_location_position_age_seconds` | How old a position was when it arrived (phone clock): late arrivals show before queries go quiet |
| `courier_location_events_dropped_total{reason}` | Events not published (`queue_full`, `publish_failed`) |

Plus the RED metrics of every endpoint and the `ServiceDown` alert
([runbook](../../docs/runbooks/service-down.md)).

| Where | What it shows |
|---|---|
| `cmd/courier-location/` | Config from the environment, wiring, graceful shutdown (drain, then stop outside in) |
| `cmd/locsim/` | The load scenario behind `make evidence AC=m1-location-latency` |
| `internal/domain/` | `Position`, `Query`, the event; validation; no I/O |
| `internal/ports/` | The interfaces the use cases need |
| `internal/app/` | `Record` and `Nearby`; tested with in-memory fakes, no infrastructure |
| `adapters/redisstore/` | Redis geo index plus a time index, changed together by scripts; the sweeper |
| `adapters/natsbus/` | JetStream publisher with a bounded queue |
| `adapters/httpapi/`, `grpcapi/` | HTTP API, liveness and readiness, gRPC health; both instrumented with OpenTelemetry |
| `adapters/telemetry/` | Traces and metrics over OTLP, the service's metrics; JSON logs carrying `trace_id` |

## Run it against the lite profile

```bash
make up   # also starts this service on 127.0.0.1:8081
curl -s -X POST 127.0.0.1:8081/v1/positions -H 'Content-Type: application/json' \
  -d '{"positions":[{"courier_id":"c1","lat":40.4168,"lng":-3.7038,"recorded_at":"'"$(date -u +%FT%TZ)"'"}]}'
curl -s -X POST 127.0.0.1:8081/v1/couriers/nearby -H 'Content-Type: application/json' \
  -d '{"lat":40.4168,"lng":-3.7038,"radius_m":500}'
```

| Variable | Default | |
|---|---|---|
| `REDIS_ADDR` | `127.0.0.1:6379` | The cache Redis, never the queue |
| `NATS_URL` | `nats://127.0.0.1:4222` | |
| `POSITION_RETENTION` | `30m` | How long after being received a position is kept. At least 30 s |
| `SWEEP_INTERVAL` | `1m` | How often expired positions are deleted. Retention plus this must not exceed 1 h, or the service does not start |
| `HTTP_ADDR`, `GRPC_ADDR` | `:8080`, `:9090` | |
| `SHUTDOWN_TIMEOUT`, `DRAIN_DELAY` | `25s`, `5s` | Readiness fails for `DRAIN_DELAY` before servers stop |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | unset | Setting it (or `OTEL_EXPORT=true`) enables export |
| `LOG_LEVEL`, `VERSION` | `info`, `dev` | |

## Tests

`go test -short ./...` runs everything that needs no infrastructure. Without `-short`, adapter
tests start Redis and NATS with testcontainers; they skip when Docker is missing locally and fail
when it is missing in CI. The acceptance evidence is `make evidence AC=m1-location-<name>`.
