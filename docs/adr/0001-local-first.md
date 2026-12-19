# 0001. Local-first platform, portable to any Kubernetes

**Context.** No paid cloud. Development machine: Apple Silicon (arm64), 24 GB RAM.

**Decision.** Everything runs in Docker. Two profiles: `lite` (docker compose, with the
`grafana/otel-lgtm` all-in-one image for observability) and `full` (k3d with Argo CD, Argo Rollouts,
Kyverno, the observability stack and Chaos Mesh). Everything is installed with Helm and Argo CD, so
moving to a VPS or a cloud means changing values only. Backstage is off by default.

GitHub is connected to the laptop without opening any ports:
- Argo CD **pulls** from GitHub.
- Alertmanager calls the GitHub API **outbound** to open issues.
- CI and the per-PR ephemeral environments (kind) run on GitHub-hosted runners.
- Agents that act on "production" run locally.

**Consequences.**
- "Production" is only up while the laptop is on.
- Every image must be multi-arch (arm64 first).
- The full profile's memory budget is a tracked constraint.
