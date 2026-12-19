# Epics: everything Recadia could build

Each line is a candidate issue: a business problem with a verifiable Definition of Done. Lines marked
★ belong to the first vertical slice (M0 to M3). Write issues from these following
[Writing issues](../playbook/writing-issues.md); do not copy them as task lists.

## E0. Base platform ★
- One-command local platform (`make up`), with `lite` (docker compose) and `full` (k3d) profiles; arm64 first.
- Argo CD app-of-apps; environments are folders in `gitops/`.
- Ingress with TLS (cert-manager with a local CA), `*.localtest.me` hosts, HTTP to HTTPS redirect.
- Multi-arch images on GHCR.
- Secrets in OpenBao + External Secrets; none in the repo; rotation demonstrated.

## E1. Observability ★
- OpenTelemetry in every service; structured logs carrying `trace_id`; log-to-trace links in Grafana.
- Prometheus (or Mimir), Loki, Tempo, Grafana.
- Dashboards as code, reviewed in PRs.
- Alert rules as code with `promtool` tests; no runbook, no merge.
- SLOs with Sloth and burn-rate alerts for checkout, dispatch and tracking.
- Change annotations in Grafana (deploy, flag, migration, chaos experiment).
- Error tracking (GlitchTip).
- Alert-fatigue report.
- **Business calendar** (`platform/calendar/`: holidays per country and region, events, promotions, DST) used by `city-sim` and by business-volume alerts, which compare against a calendar-adjusted expectation and are annotated with known events.

## E2. Safe deploys (the showcase thesis) ★
- Argo Rollouts canary (10/50/100) with **canary vs stable** analysis.
- Automatic rollback demonstrated with an injected fault in the new version.
- **Post-deploy prediction** declared in the PR and checked after deploy against Prometheus and Loki.
- Feature flags to separate deploy from release; flags have an owner and an expiry date.
- Deploy freeze windows (no deploys during the dinner peak) enforced by policy.
- Expand/contract: code compatible with both schemas ships before the migration that needs it.

## E3. Golden path
- Go service template (hexagonal, OTel, health and readiness, graceful shutdown, config, Makefile).
- One chart (or KRO definition) generating Deployment, HPA, PDB, Service, Ingress and ServiceMonitor from a short manifest.
- Reusable CI workflows: lint, test, build, scan, sign, deploy.
- Service scorecard: SLO, runbook, owner, tested alerts, resource limits.
- Backstage (optional) with catalog, APIs and TechDocs.

## E4. Edge, gateway and rate limiting
- Declarative gateway per audience (customer, courier, merchant, back office).
- **Rate limiting:**
  - per IP, per user and per API client;
  - global with Redis, returning `429` and `Retry-After`;
  - a separate budget for courier apps that send positions every few seconds;
  - shadow mode before enforcing.
- Priority load shedding: under pressure, catalog browsing degrades before checkout does.
- Timeouts and request size limits at the edge; CORS; a basic WAF (Coraza with the OWASP CRS rules).
- JWT validation at the edge; identity propagated to services.

## E5. Data: MySQL, Redis, S3
- MySQL 8 behind ProxySQL with a read replica; heavy reads go to the replica.
- **Online migrations** with Atlas (gh-ost for large tables); dry run and lint mandatory in CI;
  dangerous patterns blocked (NOT NULL without default, unbounded backfills in the migration itself).
- Backups to object storage and a **tested restore** on a schedule. A backup never restored does not count.
- **Redis:** cache with TTL plus jitter and single-flight; GEO for couriers; rate-limit counters;
  locks with expiry; eviction and persistence chosen per use.
- **S3 (SeaweedFS locally):** product images and invoice PDFs; short-lived presigned URLs; versioning;
  lifecycle rules; encryption at rest.
- Outbox pattern for publishing events.

## E6. Messaging and jobs
- NATS JetStream streams per domain; protobuf schemas in a central registry; Buf lint and breaking checks.
- Idempotent consumers; retries with backoff and jitter; dead-letter stream with alert and manual replay.
- Lag per consumer, and alerts on **oldest message age**, not queue length.
- An embedded NATS server in tests.
- **asynq** for deferred work (tax submissions, payouts, provider retries), with asynqmon, unique
  tasks to avoid duplicate chains, and per-queue priorities.

## E7. Contracts and APIs
- gRPC between services, OpenAPI at the edge, AsyncAPI for events, generated clients.
- Breaking changes fail CI unless a new version is introduced.

## E8. Security, identity, compliance
- Keycloak for staff and **one account per agent** with short-lived, least-privilege tokens.
- Kyverno: no `:latest`, no root, limits required, signed images only.
- SBOM (Syft), Trivy, Renovate, CodeQL, secret scanning.
- NetworkPolicies.
- **Personal data as code:** annotations, a linter, a redacting logger, end-to-end erasure (DB, S3, logs).
- Audit log of back-office and agent actions.
- **Blue team: abuse and attack detection** (always against our own local environment; every control has a detection, not only a prevention):
  - **Credential stuffing** on customer login: rate limits per account and per IP, progressive lockout, breached-password check (k-anonymity range API), MFA for staff and couriers, alert on the failed-login ratio.
  - **Layer-7 DoS**: rate limits, priority load shedding, and the edge as the only entry; a k6 scenario that provokes it, with an alert.
  - **Broken object-level authorisation (IDOR)**: every resource read checks ownership; a shadow review check looks for it, since it is the classic bug in generated code.
  - **Forged webhooks**: payment-provider callbacks verified by signature and timestamp; replays rejected.
  - **SSRF** through image-by-URL uploads: allow-list, no internal ranges, fetch through a proxy.
  - **Promo and refund abuse** from customers and from the back office: velocity rules, approval above a threshold, audit.
  - **Secrets and tokens in logs**: redaction, plus secret scanning on logs as well as code.
  - Security events (logins, lockouts, admin actions, reveals) in their own log stream with retention and alerts.

## E9. Operations
- **Production jobs only by PR:** a CLI writes a Job (SQL, script or call); Argo CD applies it; the output is kept.
- Back-office bulk actions with **cap, lock, dry run and audit**.
- Runbooks (MkDocs, Diátaxis) linked from every alert.
- On-call routing by severity (chat, issue, page) with Grafana OnCall OSS or ntfy.
- Postmortem template: a timeline built from the change annotations, and actions with owners.

## E10. Reliability
- Timeouts on every client (lint-enforced); circuit breakers with declared fallbacks; criticality tiers.
- Retry budgets; HPA tuning; PDBs; graceful shutdown; readiness separate from liveness.
- k6 load profiles from real demand shapes (lunch, dinner, rain, match day).
- Chaos Mesh experiments on a schedule; documented game days.
- **Second payment provider (fallback):**
  - health-based routing between two providers (two fakes, or one in test mode and one fake), with a circuit breaker;
  - the same idempotency key across providers;
  - reconciliation of both;
  - the real catch: **cards saved with provider A cannot be charged through provider B**, so the fallback covers new cards (or network tokens) and the rest degrades explicitly ("pay with another method", or cash where allowed).
- Degraded modes declared per dependency: what the customer sees when payments, maps or the tax authority are down.

## E11. Cost
- OpenCost per namespace and service; cost per agent from LiteLLM; cost per delivered order as a business metric.

## E12. The AI-SDLC itself
- Agent contracts and swappable runners (Claude Code; open harness via LiteLLM to Ollama or free models).
- Issue template; risk classifier in CI (shadow first); per-concern review checks (shadow first).
- Evidence convention, then the blind auditor.
- Verify in an ephemeral environment per PR with `city-sim` traffic.
- **Deterministic `city-sim` scenarios** (seed, duration, fault schedule) so evidence and evals are repeatable.
- Agent work queue with low concurrency and priorities; a global and per-agent **kill switch** plus its runbook.
- Baseline: M0 measured; selected M1 issues solved by hand and by the flow for comparison.
- Triage agent (timeline from change annotations, a labelled hypothesis); fix agent.
- Learn agent (recurring review feedback becomes skill changes; always high risk).
- Eval set from seeded incidents; re-run on every skill or model change.
- AI-SDLC dashboard (see [the flow](../playbook/ai-sdlc.md#what-is-measured)).

## E13. Product
The services in [the company](../company/overview.md), each written as business problems ("couriers
receive orders from closed merchants"), not as technical tasks.

## E14. Agent access layer (MCP)
How agents see and touch the system. Agents never get raw credentials: reads go through tools with
identity, scopes, masking and audit; writes go through pull requests.

- **Observability MCP** (read-only): PromQL, LogQL and TraceQL queries, dashboards, alerts, change
  annotations. An off-the-shelf server (e.g. Grafana's MCP server) behind a per-agent, read-only token.
- **GitHub MCP**: issues, PRs, CI runs, review comments, scoped per agent.
- **Kubernetes MCP, read-only**: pods, events, rollout status and logs of the agent's environment. No exec, no writes.
- **Recadia ops gateway, built in-house** (the showcase piece):
  - **named operations** over the services ("get order", "list stuck invoices", "payment history"),
    never free SQL;
  - each operation with a role, a rate quota and a row/time limit;
  - **personal data masked by default**; a reveal needs a reason **written by a human**, never
    generated by the agent, and is audited under that human's name;
  - every call carries the agent identity *and* the human or issue it acts for, and lands in the
    audit log;
  - exposed as OpenAPI and MCP from the same catalog;
  - commands that change data are not offered; they go through the production-jobs-by-PR path (E9).
- **Per-agent identity**: Keycloak client per agent, short-lived tokens with minimal scopes per tool;
  the triage agent cannot write, the fix agent cannot read personal data.
- **Environment scoping**: the same tools point at the PR's ephemeral environment during Verify and
  at production during Operate; the token decides which.
- **Tool output is data, not instructions**: logs, issue text and complaints can contain injected
  instructions; seeded cases in the eval set.
- **Read cost guards**: queries go to replicas, with time limits and result caps; heavy analysis
  goes to a copy (DuckDB export), never to the primary.
- **Tool-usage metrics**: calls per agent and per tool, denials, reveals, cost. Which tools actually
  help debugging is a finding in itself.

## E15. Mobile clients
Real apps cannot be forced to update. Released versions keep calling the API for months.
- API versioning policy; a deprecation window measured in app-version adoption, not in days.
- Minimum supported version and a **forced-update** response; feature flags targeted by app version.
- `city-sim` clients send `App-Version` and `Platform` headers with a realistic version mix.
- Contract tests that replay recorded requests from old app versions against the current API.
- Mobile observability: errors and latency broken down by app version.
- **M6 (optional): a small SwiftUI courier app** (receive offer, accept, stream position, deliver)
  that goes through the flow like any other client.

## E16. Live city view
A web page that shows the company working in real time, for operations and for demos.
- A map (MapLibre GL with free OpenStreetMap-based tiles, e.g. OpenFreeMap or self-hosted Protomaps; respect tile usage policies) of one city:
  - courier dots moving;
  - orders appearing at merchants;
  - a line drawn when dispatch assigns a courier;
  - deliveries completing.
- Side tickers fed from events: orders per minute, payments authorised and failed, invoices sent, current SLO burn.
- **Incident overlay:** active alerts and running chaos experiments shown on the map, for example "payment provider A down" banners or a zone highlighted when dispatch is degraded.
- Data path: NATS events, then a small Go fan-out service, then WebSocket or SSE to the browser. No polling of databases.
- Part of the TypeScript back office. A Grafana Geomap panel is the zero-code fallback.
- A second tab, **the flow board**, shows the AI-SDLC live: open issues per phase, agents running, PRs per risk tier, last deploys and rollbacks.

## E17. Maintenance and supply chain
Things that rot without anyone changing a line.
- Renovate with **minimum release age** (a new version is not proposed until it has been public for some days), grouped updates, automerge only for low-risk updates after that age.
- GitHub Actions pinned by commit SHA; Renovate bumps the SHAs.
- Go: `go.sum` verified, the checksum database and proxy on, `-mod=readonly` in CI, and `govulncheck` (reachable vulnerabilities only).
- TypeScript: lockfile installs (`npm ci`), install scripts disabled by default, an allow-list for packages that need them.
- **A new dependency** (not a bump) needs a justification in the PR and is `risk:high`.
- CI jobs for dependency PRs have no secrets and no write tokens.
- **Expiry watch:** TLS certificates, signing keys, tokens, Go and MySQL end-of-life dates, and stale feature flags, each alerting weeks before.
- Disk and retention: logs, traces, backups and object-storage buckets have retention rules and a disk-full alert.
- Scheduled maintenance windows announced in the business calendar (no deploys, alerts annotated).
