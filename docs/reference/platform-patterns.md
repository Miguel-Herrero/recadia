# Platform patterns of a high-volume, real-time company

This is a catalogue of what mature engineering organisations running high-volume, real-time
products typically build around their services, with a free, vendor-neutral way to reproduce each
pattern on a laptop. It is the menu Recadia's issues are drawn from. It describes common industry
practice and does not document any particular company.

## Runtime and deploy

| Pattern | Why it matters at volume | Free equivalent |
|---|---|---|
| Separate clusters for production, sandbox, tooling and observability | Limits blast radius; monitoring survives a production outage | Several k3d clusters, or namespaces when RAM is short |
| Node autoscaling with spot, on-demand and arm64, plus placeholder pods for warm capacity | Real-time demand spikes (rush hour, rain) cannot wait for a node to boot | Simulate with low-priority pause pods |
| One short service manifest generating Deployment, HPA, Service, Ingress, PDB, ServiceAccount, secrets and DB credentials | Nobody hand-writes Kubernetes YAML; standards live in one place | KRO or one "golden" Helm chart |
| GitOps: a source-of-truth repo of manifests; CI writes the image tag and digest | Audit trail; rollback is a revert | Argo CD or Flux |
| Canary analysed **against the stable version** (error ratio and latency per version, no absolute thresholds) | Catches regressions caused by the deploy, not background noise | Argo Rollouts + AnalysisTemplate on Prometheus |
| Production operations (SQL, gRPC calls, scripts) only through a reviewed PR that becomes a Kubernetes Job | No direct production DB access; every change is traced | A CLI that writes a Job manifest and opens a PR; Argo CD applies it |
| Structured change log (deploys, flags, migrations, config) | "What changed just before?" is the first question in any incident | Grafana annotations from Argo CD and flag webhooks |
| Scale environments down outside working hours | Cost | kube-downscaler |

## CI/CD and supply chain

| Pattern | Free equivalent |
|---|---|
| A golden-path CLI generating CI from a small manifest of composable blocks (prepare, compile, test, lint, dockerize, deploy, catalog, code review, DB migrations, release) | GitHub Actions reusable workflows |
| Self-service infrastructure by PR (database, secret, LLM key, OIDC client, Redis, bucket) | Backstage Scaffolder or a script + PR; OpenTofu modules; SeaweedFS for buckets |
| Certified images: acceptance tests, then signing, then signature verification at admission, with an audited emergency override | Cosign + Kyverno `verifyImages` |
| SBOM per image and a queryable graph ("who uses library X version Y?") | Syft + GUAC or Dependency-Track |
| Vulnerability scanning | Trivy |
| Central dependency-update rules | Renovate |
| Static analysis and custom linters | golangci-lint with custom analyzers; SonarCloud (free for public repos) |
| Repo policy: no direct push to main, merge only when green | Branch rulesets |
| Path-based ownership and approval | CODEOWNERS |
| Stale issue and PR cleanup | actions/stale |

## Observability and alerting

| Pattern | Free equivalent |
|---|---|
| Long-term, multi-cluster metrics | Prometheus + Mimir (monolithic) or VictoriaMetrics; Grafana Alloy agents |
| Logs, with log-based rules as code | Loki |
| Traces over OTLP | Tempo + OpenTelemetry Collector |
| Dashboards as code, reviewed in PRs | grafonnet or grafanalib |
| Alert rules as code with `promtool` unit tests, CODEOWNERS, and CI that rejects alerts without a runbook or routing | `promtool test rules` in CI |
| SLOs generated from a manifest: SLIs as recording rules, multi-window multi-burn-rate alerts | Sloth or Pyrra |
| Metrics from short-lived jobs | Pushgateway |
| Synthetic probes | blackbox-exporter |
| Alert-fatigue reports (noisiest, flapping, ignored alerts) | Script against the Alertmanager API |
| Dependency graph with criticality tiers that flags a critical service depending on a less critical one without a fallback | Service mesh metrics + a script |
| Error tracking | GlitchTip or self-hosted Sentry |

## Reliability and incidents

| Pattern | Free equivalent |
|---|---|
| Incident management as code, synced with the service catalog | Grafana OnCall OSS, or GitHub issues with a template |
| On-call with severities that decide between chat, ticket and page | Grafana OnCall, ntfy |
| Runbooks as docs (Diátaxis: tutorial, how-to, explanation, reference) linked from every alert | MkDocs on GitHub Pages |
| Auto-remediation: alert, then event, then a bot changes configuration through GitOps | Alertmanager webhook, then a GitHub Action that opens a PR |
| Shared fallback and circuit-breaker libraries | sony/gobreaker |
| Systematic chaos and load testing. Often a gap even in mature companies, so a good place to stand out | k6, Chaos Mesh |

## Data and messaging

| Pattern | Free equivalent |
|---|---|
| Managed MySQL behind a connection proxy, with read replicas | MySQL 8 + ProxySQL in containers |
| Online, zero-downtime schema migrations with a mandatory dry run in CI | Atlas, gh-ost, Skeema |
| Redis, Postgres, OpenSearch, ClickHouse, object storage | All available as OSS containers; SeaweedFS or RustFS for S3 |
| A company-wide event bus: protobuf message types in a central inventory with a linter, an emulator for tests, a forwarder to the data warehouse | NATS JetStream + Buf |
| Job queues for deferred work | asynq (Go, Redis), River |
| Feature flags with SDKs and flag-hygiene policies | OpenFeature + flagd, Unleash, Flagr |

## APIs and contracts

| Pattern | Free equivalent |
|---|---|
| gRPC and OpenAPI contracts with breaking-change checks and generated clients | Buf |
| AsyncAPI for events; APIs registered in a catalog | AsyncAPI + Backstage |
| Declarative, per-domain API gateways with custom auth | Kong OSS (DB-less), Envoy Gateway |
| Ingress, certificates, DNS | ingress-nginx or Traefik, cert-manager, external-dns |
| Multi-cluster service mesh | Linkerd |
| eBPF networking with network policies as code | Cilium + Hubble |
| An "operations gateway" for non-engineers and AI agents: every call carries a human identity, per-operation roles and quotas, personal data masked unless a reveal is requested with an audited reason; exposes a catalog, OpenAPI and MCP | A small gateway + OPA + MCP. Rare and a strong showcase piece |

## Security, identity and secrets

| Pattern | Free equivalent |
|---|---|
| Staff identity provider with SSO in front of internal tools | Keycloak or Zitadel + oauth2-proxy |
| Roles and attribute-based access as code, changed by PR with per-file owners | OPA or Cedar + a policy repo |
| Short-lived, per-scope tokens for CLIs and agents (OIDC + PKCE) | Keycloak + oauth2c. This is how "each agent has its own account and permissions" is done |
| Secrets with dynamic DB credentials and an in-cluster operator | OpenBao + External Secrets |
| Tested admission policies | Kyverno |

## Developer platform

- Service catalog with components, APIs, cloud resources, teams, on-call rotations and TechDocs (Backstage).
- Scorecards per service (has an SLO, a runbook, an owner, tested alerts, resource limits), plus
  automation that turns failing checks into actionable issues.
- A nightly check that every service has a valid owner, channel and on-call.
- Cross-repo code search (livegrep or Sourcegraph).
- Reviewer rotation with Ship / Show / Ask labels.

## Data and ML

- Warehouse plus catalog and lineage (DuckDB or ClickHouse + OpenMetadata). A forwarder copies bus
  events into the lake.
- ML platform: feature store, model catalog, serving (Feast, MLflow).

## Test environments

- **Many ephemeral environments instead of one shared staging**, each with its own observability
  stack. Free equivalent: vcluster, or one namespace per PR via an Argo CD ApplicationSet PR generator,
  or kind inside CI.
- Versioned, deployable schemas per environment.
- **Trip / order simulators:** customer and courier bots per zone that generate realistic traffic.
  Key for Recadia (`city-sim`).
- Bus emulator for tests; system tests of critical paths; end-to-end tests with provider fakes.

## Compliance

- **Personal data as code:** every column and event field declares its personal-data type; CI
  enforces it; undeclared fields are cleaned up.
- Redaction libraries; selective erasure in logs for right-to-be-forgotten requests.
- **E-invoicing:** per-country tax authorities, sequential numbering invariants and legal deadlines.
  Public references: Spain's Verifactu and TicketBAI; Latin American e-invoicing regimes.

## AI-assisted engineering

- An LLM gateway with per-person, per-service and per-team keys and budgets, managed by GitOps (LiteLLM).
- Assisted review as a CI step: checks per concern that warn, never block, plus Ship / Show / Ask.
- An internal marketplace of agent skills, one owner per skill, with CI.
- Agent orchestration running harnesses in containers; MCP servers over code, catalog and context.
- An orchestrated flow: issue, plan, implementation, adversarial review, evidence, post-deploy
  verification. The valuable piece is **a prediction written before deploy and checked after it**
  against metrics and logs.
