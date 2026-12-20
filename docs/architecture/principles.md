# Architecture principles

These are the rules every service follows. Where a rule can be checked by a tool, the tool is the
rule and this page only explains it. Prose that nothing checks gets ignored by humans and agents
alike.

## Service shape: hexagonal (ports and adapters), without ceremony

Every service starts from the [service template](https://github.com/Miguel-Herrero/recadia/tree/main/platform/template/service)
(`make new-service NAME=<name>`), which already follows the rules on this page.

```
services/<name>/
  cmd/<name>/          main: wiring only (config, adapters, start/stop)
  internal/domain/     entities, value objects, invariants. No I/O, no frameworks
  internal/app/        use cases; depends on ports (interfaces) it declares
  internal/ports/      interfaces the app needs: repositories, publishers, clients
  internal/adapters/   mysql/, redis/, nats/, asynq/, http/, grpc/, providers/<name>/
  migrations/          schema migrations (Atlas); run `make migrate-hash` after adding one
  api/                 proto / OpenAPI owned by this service
```

- **Dependencies point inwards.** `domain` imports nothing from the service; `app` imports `domain`
  and `ports`; adapters import everything. Enforced by `go-arch-lint` in CI.
- **Why here:** every external provider has a fake, so adapters must be swappable; use cases are
  tested without a database; and an agent that puts SQL in a handler fails the linter instead of
  relying on a reviewer to notice.
- **Not dogma:** a service with one endpoint and no logic does not need four layers. The ADR for a
  service may say "flat" and why.

## Data

| Need | Choice | Why |
|---|---|---|
| Transactional data | **MySQL 8** behind ProxySQL, one schema per service | The industry default at high volume; online migrations and replicas are a real operational skill |
| Migrations | Atlas (declarative + versioned), **dry run and lint in CI**; gh-ost for large online changes | Large-table migrations are a classic outage source |
| Cache, geo, rate-limit counters, locks | Redis | Eviction policy and persistence decided **per use**: a cache does not persist; a queue does |
| Files | S3 API (SeaweedFS locally): presigned URLs with short expiry, versioning, lifecycle rules | Invoice PDFs, product images |
| **Work to do** (one consumer, retries, scheduling) | **asynq** (Redis) + asynqmon | Deferred jobs: tax submissions, payouts, retries with backoff |
| **Facts that happened** (many subscribers) | **NATS JetStream**, protobuf schemas in a central registry, Buf lint and breaking checks | Order and payment events between domains |

A queue is not an event bus. "Submit this invoice" is a task (asynq). "Order delivered" is an event
(NATS). Mixing them is a recurring design smell.

Every write that must also publish an event uses the **outbox pattern**. Every consumer is
**idempotent** (deduplicate by event id). Every queue and stream has a **dead-letter path** with an
alert on the **age of the oldest item**, not on its size.

## Resilience defaults

- Every outbound HTTP or gRPC client has a **timeout** (lint-enforced). No exceptions.
- Retries use exponential backoff with jitter and a **retry budget**; they respect `Retry-After`.
- Errors from providers are classified **permanent or transient** at the adapter. Only transient errors are retried.
- Circuit breakers on calls to non-critical dependencies, with a declared fallback. A critical
  service must not depend synchronously on a less critical one without a fallback.
- Readiness differs from liveness; graceful shutdown drains in-flight work; PodDisruptionBudgets everywhere.

## Observability defaults

- OpenTelemetry for traces, metrics and logs. Logs are structured JSON and carry `trace_id`.
- RED metrics per endpoint and per consumer; business metrics for the things finance and support care about.
- An alert without a runbook does not merge. Alert rules have `promtool` unit tests.
- SLOs are generated (Sloth) and alert on burn rate, not on raw thresholds.
- Never `or vector(0)` to hide an absent series; alert on absence explicitly.

## Clients you cannot update

Mobile apps stay installed for months. The API serves every supported app version:
- changes are additive;
- removals wait until the old version's share falls below the agreed threshold;
- a minimum-version response forces updates as the last resort.

Requests carry `App-Version` and `Platform`, and metrics are labelled with them.

## Contracts

- gRPC between services, OpenAPI at the edge, AsyncAPI for events. Clients are generated.
- Breaking changes fail CI unless the API gets a new version.

## Personal data

- Personal data is declared next to the schema (column annotations, proto options). A linter fails a
  change that adds an undeclared field.
- The logger redacts declared personal fields. Erasure on request covers the database, object storage and logs.

## Security

- No secrets in the repo; OpenBao + External Secrets. Images are signed (Cosign) and only signed
  images are admitted (Kyverno). SBOM per image; Trivy scan; Renovate.
- NetworkPolicies: each service talks only to what it needs.
- Every endpoint that returns a resource checks that the caller owns it (or has a role that allows it).
- Inbound webhooks are verified (signature + timestamp) and idempotent.
- Supply chain: see epic E17; dependencies are code we did not write and get reviewed as such.
