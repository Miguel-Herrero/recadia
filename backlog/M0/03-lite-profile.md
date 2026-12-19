# Run the whole platform on a laptop with one command (lite profile)
labels: built-by:hand, epic:E0
---
### In plain words
Recadia has no cloud account. All of it, including databases, queues, file storage and monitoring,
has to start on a laptop with one command and stop cleanly, so that anyone can try it and agents can
test their work against something real.

### Problem
There is no runtime environment at all.

### Objective
`make up` starts the lite profile and `make down` stops it, on Apple Silicon and on x86, with
health checks and a known memory footprint.

### Acceptance criteria
- [ ] `docker compose` lite profile with:
      - MySQL 8;
      - two Redis instances: a `cache` without persistence and a `queue` with AOF persistence;
      - NATS with JetStream;
      - MinIO with a bucket created at start-up;
      - `grafana/otel-lgtm`;
      - Mailpit.

      All have health checks.
      Evidence: `make evidence AC=m0-lite-healthy` (waits for all healthy, prints versions)
- [ ] `make up` / `make down` / `make reset` (drops volumes) work idempotently.
- [ ] `.env.example` holds every default; no secrets are committed.
- [ ] Memory used at idle is measured and written in `docs/` (an operations page).
      Evidence: `make evidence AC=m0-lite-memory`
- [ ] Grafana opens with Prometheus, Loki and Tempo datasources linked (logs to traces).

### Out of scope
Kubernetes (the full profile is M3). ProxySQL and replicas (E5).
