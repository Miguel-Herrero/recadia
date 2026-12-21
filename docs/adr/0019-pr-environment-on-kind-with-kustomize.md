# 0019. The pull request environment: kind, and plain Kustomize manifests

**Context.** Evidence ran only against the lite profile (Docker Compose). The playbook's Verify phase
asks for an ephemeral environment per pull request on Kubernetes, and M3's Argo CD will deploy the
same services to a real cluster. Manifests written only for the test cluster would be written twice.

**Decision.**

- **kind, in the job.** `make env-up` creates a kind cluster (`recadia-env`) on the machine that runs
  it: a GitHub-hosted runner in `.github/workflows/env.yml`, or a laptop. Nothing outlives the job and
  there is nothing to pay for. kind is built by `go install` from a pinned module version, so the Go
  checksum database verifies it, as it does for the pinned linter.
- **Plain Kustomize, base and overlay.** `platform/k8s/base` holds the Deployments, Services and
  PodDisruptionBudgets of every service and of MySQL, the cache Redis and NATS, with no namespace and
  no cluster-specific value; images are the registry names. `platform/k8s/overlays/kind` sets the
  namespace, points the images at the ones built from the checkout and says never to pull them. Argo
  CD understands Kustomize natively, so M3 adds an overlay with registry digests and reuses the base.
  Helm was not chosen: the manifests have no loops or conditions that need templating, and a chart
  would be one more thing for agents to get wrong.
- **Images come from the checkout, not from the registry.** Pull request builds are never pushed
  (`m0-image-pr-not-pushed`), so `env-up` builds each `services/*/Dockerfile` for the host's
  architecture and loads it into the nodes. The images are the same Dockerfiles CI scans and signs
  on `main`; what is not exercised here is the multi-architecture build (`images.yml`).
- **A service cannot be left out.** `make env-check` fails when a directory in `services/` has no
  manifest, no entry in the base kustomization or no image entry in the overlay; it also checks
  readiness probes, requests and limits and a PodDisruptionBudget on every Deployment.
- **Same scenario, same thresholds.** The scenario is played by the `city-sim` in the cluster through
  `scripts/sim.sh` (`SIM_URL`), which fails unless the scenario's own checks pass; `m2-env-sim` adds
  the per-stage and delivered-in-database checks of the lite evidence.
- **Not in the cluster:** the observability stack (services export nothing without an OTLP endpoint),
  the queue Redis, S3 and Mailpit: no service depends on them yet. Add each to the base with the first
  service that does.

**Consequences.**

- Migrations are applied from outside the cluster (Atlas through a port-forward), as in the lite
  profile. Argo CD will need them as a pre-sync Job in M3; that is recorded here, not solved.
- The MySQL root password is created by `env-up` from `.env.example`'s laptop-only value, in a
  Secret the manifests only reference. M3 replaces the Secret with External Secrets.
- Metrics and alerts are not checked in this environment; the lite profile still proves them.
- The cluster is single-node and one replica per service: it proves the services start and work
  together under Kubernetes, not that they survive a node loss. The PodDisruptionBudgets are in place
  for the real cluster.
- No NetworkPolicies or Kyverno admission yet: the manifests follow the Definition of Done's rules
  by checking them in `env-check`, not by running the policies (no policy exists in the repository
  to run).
