# Architecture Decision Records

| # | Decision | Status |
|---|---|---|
| [0001](0001-local-first.md) | Local-first platform, portable to any Kubernetes | Accepted |
| [0002](0002-public-monorepo.md) | One public monorepo | Accepted |
| [0003](0003-model-agnostic-agents.md) | Agents are contracts; runners are swappable | Accepted |
| [0004](0004-risk-tiers-and-agent-permissions.md) | Risk tiers applied by CI; agents never deploy | Accepted |
| [0005](0005-go-hexagonal.md) | Go services, hexagonal layout enforced by a linter | Accepted |
| [0006](0006-mysql-asynq-nats.md) | MySQL for state, asynq for work, NATS JetStream for events | Accepted |
| [0007](0007-docs-single-source.md) | `docs/` is the single source for people and agents | Accepted |
| [0008](0008-hand-built-bootstrap.md) | M0 is built by hand; everything after goes through the flow | Accepted |
| [0009](0009-agent-access-through-tools.md) | Agents access the system through scoped tools, never raw credentials | Accepted |
| [0010](0010-local-object-storage.md) | SeaweedFS for local S3-compatible storage | Accepted |
| [0011](0011-service-template-and-migration-lint.md) | A living service template, standalone modules, and Atlas community edition | Accepted |
| [0012](0012-observability-as-code.md) | Dashboards, alerts and SLOs as code, checked in CI | Accepted |
| [0013](0013-orders-service.md) | Orders: forward-only states, one lock per order, events from an outbox | Accepted |
| [0014](0014-courier-location-service.md) | Courier location: latest position in Redis, HTTP batches, short-lived events | Accepted |
| [0015](0015-dispatch-service.md) | Dispatch: one courier at a time, nearest first; the database enforces one order per courier | Accepted |
| [0016](0016-city-sim-service.md) | City-sim: a seeded plan of customers, shops and couriers, played against the real APIs | Accepted |
| [0017](0017-city-view-service.md) | City-view: the city on a map, live, from the events alone and no database | Accepted |
| [0018](0018-observability-mcp.md) | Grafana's MCP server, read-only, for agents to see metrics, logs and traces | Accepted |
| [0019](0019-pr-environment-on-kind-with-kustomize.md) | Pull request environment: kind in the job, plain Kustomize base and overlay | Accepted |
| [0020](0020-kubernetes-mcp.md) | A read-only Kubernetes MCP server in the pull request environment | Accepted |
| [0021](0021-full-profile-k3d-and-argo-cd.md) | Full profile: k3d, Argo CD core, an environment folder in `gitops/` | Accepted |
| [0022](0022-canary-releases-with-argo-rollouts.md) | Canary releases: Argo Rollouts, replica-weighted steps, a Prometheus analysis, a build-tag fault | Accepted |
| [0023](0023-outbox-publish-order.md) | Outbox events are published in the order they were saved, by a sequence column | Accepted |
| [0024](0024-ops-gateway.md) | An ops gateway: agents read orders and dispatch through named, masked, audited operations | Accepted |

Template: Context, Decision, Consequences. Keep each under a page.
