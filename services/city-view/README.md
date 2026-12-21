# city-view

The city working, live, on a map. Owned by **Logistics**. It reads the order, courier position and
dispatch events off the bus and streams them to a web page with Server-Sent Events. It has no
database and writes nothing; [ADR 0017](../../docs/adr/0017-city-view-service.md) has the decisions.

Open <http://127.0.0.1:8084> after `make up`, then play a scenario (`make sim SCENARIO=evening-smoke`):
couriers move, orders appear at shops, a line joins a courier to the order they go for, and a
delivered order disappears. The map needs the internet for its tiles.

| Where | What it does |
|---|---|
| `cmd/city-view/` | Config from the environment, wiring, graceful shutdown (drain, end the streams, stop) |
| `internal/domain/` | Reads an event into what it says; the order states, the changes a browser is told |
| `internal/ports/` | `Sink` (events in), `Live` (state and changes out), `Metrics` |
| `internal/app/` | `View`: the picture in memory, the one-per-second throttle per courier, fan-out to browsers |
| `adapters/natsfeed/` | Ordered JetStream consumers: replay the recent history, then follow; no state on the server |
| `adapters/httpapi/` | `GET /events` (SSE), the embedded page (`web/`), health |
| `adapters/telemetry/` | Traces, metrics over OTLP, JSON logs carrying `trace_id` |

## The stream

`GET /events` answers `text/event-stream`: `config` (tile URL, attribution, where to start),
`snapshot` (every courier's last position and every open order), then `position`, `courier_gone`,
`order_opened`, `order_updated`, `assigned` and `order_closed`. A browser that reconnects receives
the snapshot again.

## Configuration

| Variable | Default | |
|---|---|---|
| `HTTP_ADDR` | `:8080` | Publish it on the loopback only: the page has no login |
| `NATS_URL` | `nats://127.0.0.1:4222` | |
| `TILE_URL`, `TILE_ATTRIBUTION` | OpenStreetMap's tile server and its attribution | Read the provider's usage policy before changing, or before using it for more than a laptop |
| `TILE_MAX_ZOOM`, `MAP_CENTER`, `MAP_ZOOM` | `19`, `40.4168,-3.7038`, `12` | Where the map starts, until the city has something to show |
| `REPLAY` | `6h` | How far back orders and assignments are read when the service starts |
| `STALE_AFTER` | `2m` | A courier that reports nothing for this long leaves the map |
| `MAX_CLIENTS` | `50` | Browsers served at once; more get `503` with `Retry-After` |
| `READY_GRACE` | `30s` | How long readiness waits for the history before giving up on it |
| `SHUTDOWN_TIMEOUT`, `DRAIN_DELAY` | `25s`, `5s` | |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | unset | Setting it (or `OTEL_EXPORT=true`) enables export |
| `LOG_LEVEL`, `VERSION` | `info`, `dev` | |

## Metrics

`city_view_events_received_total{kind}` (events read), `city_view_changes_total{kind}` (changes
decided, once however many browsers), `city_view_events_streamed_total{kind}` (written to browsers),
`city_view_events_malformed_total`, `city_view_clients_dropped_total`, and the gauges
`city_view_clients` and `city_view_open_orders`. For `kind="position"`, changes divided by received
is how much the throttle coalesces.

## Tests

`go test -short ./...` runs what needs no infrastructure. Without `-short`, the bus adapter tests
start NATS with testcontainers; they skip when Docker is missing locally and fail when it is
missing in CI.
