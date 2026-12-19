# A service template that makes the right thing the easy thing
labels: built-by:hand, epic:E3
---
### In plain words
Recadia will have more than a dozen services, many of them written by agents. If each one starts
from scratch, each one gets timeouts, retries, logging and database handling slightly wrong in its
own way. A single starting point that already does these right means new services begin correct
and stay consistent.

### Problem
There is no service skeleton. The architecture principles exist only as prose.

### Objective
`make new-service NAME=<x>` creates a service that follows the architecture principles. It already
has working examples of each adapter type and passes every check out of the box.

### Acceptance criteria
- [ ] The generated service has:
      - the hexagonal layout;
      - config from the environment;
      - HTTP and gRPC servers;
      - health and readiness endpoints;
      - graceful shutdown;
      - OpenTelemetry (traces, metrics, JSON logs with `trace_id`).

      Evidence: `make evidence AC=m0-template-generate` (generates, builds, lints and tests a throwaway service)
- [ ] Example adapters:
      - MySQL repository with an Atlas migration;
      - asynq task producer and worker;
      - NATS JetStream publisher via an **outbox** and an idempotent consumer;
      - an outbound HTTP client with timeout, retry budget and permanent/transient classification;
      - a fake provider.
- [ ] Use-case tests run without infrastructure; adapter tests use testcontainers against MySQL, Redis and NATS.
      Evidence: `make evidence AC=m0-template-tests`
- [ ] Atlas lint and dry run run in CI for migrations.
      Evidence: a fixture migration adding `NOT NULL` without a default fails CI
- [ ] Multi-arch distroless image builds (see the container images issue).

### Out of scope
Any business logic. Kubernetes manifests (M3).
