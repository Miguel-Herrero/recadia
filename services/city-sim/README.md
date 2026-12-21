# city-sim

Plays a simulated evening in a city against the real services: customers order, shops accept,
couriers move and deliver. A scenario file says what the evening is; its seed decides the rest, so
the same seed always plans the same actions ([ADR 0016](../../docs/adr/0016-city-sim-service.md)).

```bash
make sim SCENARIO=evening-smoke     # about 3 minutes: starts the lite profile if needed, plays it, prints the verdict
make sim SCENARIO=dinner-peak       # about 12 minutes: also checks 99% of first offers within 30 s
make sim SCENARIO=dinner-peak SEED=7 SPEED=30
```

Without Docker, and without calling anything:

```bash
cd services/city-sim
go run ./cmd/city-sim validate                       # every file in scenarios/
go run ./cmd/city-sim plan -scenario dinner-peak     # the planned actions, one per line, and their digest
go run ./cmd/city-sim plan -scenario dinner-peak -seed 5 | head -1
```

## A scenario

`scenarios/<name>.json`, the file named after the scenario. Unknown fields are an error.

| Field | Meaning |
|---|---|
| `city` | `madrid`, `barcelona` or `lisbon`: where it happens, and the company-scale volume of one city |
| `seed` | Not zero. Decides the whole plan |
| `duration` | Simulated time (`"2h30m"`) |
| `scale` | Share of the company's volume: `0.05` is 1/20 |
| `speed` | Simulated seconds per second of real time. Changes how long a run takes, never what is planned |
| `demand` | Points `{at, level}` from `0s` to `duration`; `level` is a share of the peak, straight lines between points |
| `checks` | Optional. `first_offer_within` and `first_offer_share`: what share of accepted orders must be offered to a courier within that time of the shop's accept, measured on the bus. `min_orders`: how many orders make that share mean something (the validator refuses a minimum under 1/(1-share)) |

## What a run does

For each planned order: places it on **orders**, has the shop accept it, waits for **dispatch** to
announce an offer on the bus, answers as a courier (accept, reject or let it expire), rides the
courier to the shop and to the customer, and moves the order through `preparing`, `picked_up` and
`delivered`. Every courier reports a position to **courier-location** every 4 s while they ride.

Counts, labelled with `scenario` and `run`: `city_sim_orders_total{stage}` (`placed`, `accepted`,
`offered`, `picked_up`, `delivered`), `city_sim_courier_answers_total{answer}`,
`city_sim_first_offer_total{result}` (`within`, `late`, `never`), `city_sim_first_offer_seconds`,
`city_sim_failures_total{what}`, and `city_sim_runs_active`.

A run **fails** when a call to a service failed, when no order was delivered, or when a check of
its scenario is not met.

## Service

`city-sim serve` (the container's default command):

| | |
|---|---|
| `POST /v1/runs` `{"scenario": "<name>", "seed": n, "speed": n}` | Plays a scenario in the background. `seed` and `speed` are optional. 202, or 409 while another run is being played, 404 unknown scenario, 422 invalid |
| `GET /v1/runs/{id}` | `running`, `passed`, `failed` or `error`; when over, the report as text and what failed |
| `GET /healthz`, `GET /readyz` | Liveness, and readiness (fails while draining) |

No authentication: it creates orders. Keep it on the internal network of a lite or ephemeral
environment.

| Variable | Default | |
|---|---|---|
| `ORDERS_URL`, `COURIER_LOCATION_URL`, `DISPATCH_URL` | `http://127.0.0.1:` + the lite ports | |
| `NATS_URL` | `nats://127.0.0.1:4222` | |
| `SCENARIOS_DIR` | `scenarios` (`/scenarios` in the image) | |
| `HTTP_ADDR` | `:8080` | |
| `REPORT_EVERY` | `4s` | Up to `20s`: courier-location forgets a position after 30 s |
| `SHUTDOWN_TIMEOUT`, `DRAIN_DELAY` | `25s`, `5s` | Readiness fails for `DRAIN_DELAY` before the server stops |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | unset | Setting it (or `OTEL_EXPORT=true`) enables export |
| `LOG_LEVEL`, `VERSION` | `info`, `dev` | |

## Layout

| Where | What |
|---|---|
| `cmd/city-sim/` | Commands, config, wiring |
| `internal/domain/` | Scenario, plan, rides: no I/O |
| `internal/ports/` | What the simulator needs from the services |
| `internal/app/` | The runner that plays a plan, and the manager that plays one run at a time |
| `internal/adapters/httpsvc/` | Clients of orders, courier-location and dispatch: timeouts, bounded retries where repeating is harmless |
| `internal/adapters/natsfeed/` | Offers on the bus |
| `internal/adapters/fake/` | A small city in memory, for tests |
| `internal/adapters/httpapi/`, `telemetry/` | The service's API; metrics, traces and logs |

`go test ./...` needs no infrastructure.
