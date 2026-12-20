# Service template

The starting point for every Go service: `make new-service NAME=<name>`. It follows the
[architecture principles](../../../docs/architecture/principles.md) and passes every check as
generated. `Item` is a placeholder: replace it with the service's own domain.

| Where | What it shows |
|---|---|
| `cmd/template/` | Config from the environment, wiring, graceful shutdown (drain, then stop outside in) |
| `internal/domain/` | An entity with invariants and an event; no I/O |
| `internal/ports/` | The interfaces the use cases need |
| `internal/app/` | Use cases, the outbox relay; tested with in-memory fakes, no infrastructure |
| `adapters/mysql/` | Repository, outbox (`FOR UPDATE SKIP LOCKED`) and an idempotent projection |
| `adapters/asynqtask/` | A task producer (deduplicated by task ID) and its worker |
| `adapters/natsbus/` | JetStream publisher (deduplicated by event ID) and a durable consumer that retries, or drops what can never succeed |
| `adapters/provider/` | Outbound HTTP: timeout, permanent/transient errors, backoff with jitter, `Retry-After`, retry budget, and a fake |
| `adapters/httpapi/`, `grpcapi/` | HTTP API, liveness and readiness, gRPC health; both instrumented with OpenTelemetry |
| `adapters/telemetry/` | Traces and metrics over OTLP, including the age of the oldest unpublished outbox event (`<service>_outbox_oldest_pending_age_seconds`; each service brings its own alert); JSON logs carrying `trace_id` |
| `migrations/` | Atlas versioned migrations, linted in CI (`make migrate-lint`) |

## Run it against the lite profile

```bash
make up
bin/atlas-v1.4.0 migrate apply --dir file://platform/template/service/migrations \
  --url "mysql://root:recadia-local@127.0.0.1:3306/recadia"
cd platform/template/service
MYSQL_DSN='root:recadia-local@tcp(127.0.0.1:3306)/recadia' \
OTEL_EXPORTER_OTLP_ENDPOINT=http://127.0.0.1:4317 OTEL_EXPORTER_OTLP_INSECURE=true \
go run ./cmd/template
```

| Variable | Default | |
|---|---|---|
| `MYSQL_DSN` | required | |
| `HTTP_ADDR`, `GRPC_ADDR` | `:8080`, `:9090` | |
| `REDIS_QUEUE_ADDR` | `127.0.0.1:6380` | The queue Redis, never the cache |
| `NATS_URL` | `nats://127.0.0.1:4222` | |
| `PROVIDER_URL`, `PROVIDER_TIMEOUT` | fake, `2s` | Empty URL uses the fake provider |
| `SHUTDOWN_TIMEOUT`, `DRAIN_DELAY` | `25s`, `5s` | Readiness fails for `DRAIN_DELAY` before servers stop |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | unset | Setting it (or `OTEL_EXPORT=true`) enables export |
| `LOG_LEVEL`, `VERSION` | `info`, `dev` | |

## Tests

`go test -short ./...` runs everything that needs no infrastructure. Without `-short`, adapter
tests start MySQL, Redis and NATS with testcontainers; they skip when Docker is missing locally
and fail when it is missing in CI.
