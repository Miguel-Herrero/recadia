# courier-location

Keeps where each courier is now, so dispatch can ask who is near a point (team: Logistics). Only the
latest position per courier is kept; a courier is visible for 30 s after their last position, and
the position is deleted within an hour. Created from the [service template](../../platform/template/service)
and [recorded in ADR 0014](../../docs/adr/0014-courier-location-service.md).

## API

| Request | |
|---|---|
| `POST /v1/positions` | Body: `{"positions": [{"courier_id", "lat", "lng", "at"}]}`, 1-500, `at` is the phone's time (RFC 3339). `200` with `stored` and `stale` (an equal or newer position was already stored). `400` if any position is invalid; nothing is stored |
| `GET /v1/couriers/nearby?lat=&lng=&radius_m=[&limit=]` | Couriers within `radius_m` (up to 50 km) whose last position is under 30 s old, nearest first, with `distance_m` and `at`. `limit` 1-200, default 20. `400` for invalid coordinates |

## Events

Every stored position is published on NATS JetStream (stream `LOCATIONS`, kept for as long as
positions are) as `locations.courier.position_reported.v1`, JSON: `courier_id`, `lat`, `lng`, `at`.
Publishing is best effort: a lost event is superseded by the courier's next position.

## Configuration

| Variable | Default | |
|---|---|---|
| `HTTP_ADDR` | `:8080` | |
| `REDIS_CACHE_ADDR` | `127.0.0.1:6379` | The lite profile's Valkey cache |
| `NATS_URL` | `nats://127.0.0.1:4222` | |
| `FRESHNESS` | `30s` | How long a courier stays visible after their last position |
| `RETENTION` | `1h` | How long a position is kept after it was received; also the stream's max age |
| `JANITOR_INTERVAL` | `1m` | How often expired positions are deleted |

| Where | What it shows |
|---|---|
| `cmd/courier-location/` | Config from the environment, wiring, graceful shutdown |
| `internal/domain/` | `Position`, `Search` and their validation; no I/O |
| `internal/app/` | Reporting, the nearby query, the janitor |
| `internal/adapters/valkey/` | The geo set and the two time sets, and the Lua script that keeps the newest position |
| `internal/adapters/httpapi/` | The API and health endpoints |
| `internal/adapters/natsbus/` | The stream and the publisher |

Load test: `tools/cmd/locationload` plays the phones (`make evidence AC=m1-location-latency`).
