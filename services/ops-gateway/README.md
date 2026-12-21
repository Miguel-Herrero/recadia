# ops-gateway

How agents look at orders and dispatch: a short catalog of named, read-only operations, with
personal data masked, a caller and a purpose on every call, and an audit log. Offered as HTTP and as
MCP from the same catalog. Owner: Platform. Design and limits: [ADR 0024](../../docs/adr/0024-ops-gateway.md);
how an agent connects: [docs/playbook/agents.md](../../docs/playbook/agents.md#looking-at-orders-and-dispatch-the-ops-gateway).

| Where | What it shows |
|---|---|
| `internal/domain/` | The catalog (operations, arguments, limits), identity rules, the masker, what an answer and an audit entry are. No I/O |
| `internal/ports/` | `Reader` (what the services keep), `Auditor`, `Metrics` |
| `internal/app/` | `Gateway.Call`: identity, operation, arguments, limits, masking, audit. The operations are in `operations.go` |
| `adapters/mysql/` | The reader over the databases of orders and dispatch, and the audit log. Fixed statements only |
| `adapters/httpapi/` | `/v1/operations`, `/mcp` (hand-written MCP: `initialize`, `ping`, `tools/list`, `tools/call`), health |
| `adapters/fake/` | In-memory reader, audit and metrics for tests |
| `migrations/` | The audit log (database `recadia_ops`) |
| `grants.sql` | The two MySQL accounts: `ops_reader` selects named columns, `ops_audit` inserts |

## Adding an operation

1. Describe it in `domain.DefaultCatalog()` (name, typed arguments, row limit, time limit).
2. Implement it in `internal/app/operations.go` and register it in `runners()`. `app.New` fails when the
   catalog and the implementations differ.
3. If it needs a column, add a method to `ports.Reader`, its fixed statement to `adapters/mysql`, and
   the column to `grants.sql`. Mask what comes back in `domain/mask.go`.
4. Extend the evidence (`m4-ops-gateway-*`). HTTP and MCP pick the operation up on their own.

## Run it against the lite profile

`make up` starts it on <http://127.0.0.1:8085>. To run it from source against the lite MySQL (after
`make up`, which creates the accounts):

```bash
cd services/ops-gateway
OPS_READ_DSN='ops_reader:ops-reader-local@tcp(127.0.0.1:3306)/' \
OPS_AUDIT_DSN='ops_audit:ops-audit-local@tcp(127.0.0.1:3306)/recadia_ops' \
OPS_MASK_KEY=recadia-local-mask-key HTTP_ADDR=127.0.0.1:18085 go run ./cmd/ops-gateway
```

| Variable | Default | |
|---|---|---|
| `OPS_READ_DSN`, `OPS_AUDIT_DSN` | required | The read DSN names no database: `OPS_ORDERS_DB` and `OPS_DISPATCH_DB` do |
| `OPS_MASK_KEY` | required | At least 16 characters; keys the pseudonyms |
| `OPS_ORDERS_DB`, `OPS_DISPATCH_DB` | `recadia`, `recadia_dispatch` | |
| `OPS_MAX_ROWS`, `OPS_TIME_LIMIT` | unset | Lower every operation's limits; never raise them |
| `HTTP_ADDR` | `:8080` | |
| `SHUTDOWN_TIMEOUT`, `DRAIN_DELAY` | `25s`, `5s` | Readiness fails for `DRAIN_DELAY` before the server stops |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | unset | Setting it (or `OTEL_EXPORT=true`) enables export |
| `LOG_LEVEL`, `VERSION` | `info`, `dev` | |

Metrics: `ops_gateway_calls_total{operation,outcome}`, `ops_gateway_call_duration_seconds{operation}`,
`ops_gateway_audit_failures_total`.

## Tests

`go test -short ./...` runs everything that needs no infrastructure. Without `-short`, the MySQL adapter
tests start a MySQL with testcontainers, load the migrations of orders, dispatch and this service and
apply `grants.sql`, so they check the queries under the real grants; they skip when Docker is missing
locally and fail when it is missing in CI.
