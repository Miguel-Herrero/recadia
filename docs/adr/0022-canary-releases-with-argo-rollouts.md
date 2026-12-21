# 0022. Canary releases: Argo Rollouts, replica-weighted steps, a Prometheus analysis

**Context.** In the full profile ([ADR 0021](0021-full-profile-k3d-and-argo-cd.md)) a release is a change
of image tag in `gitops/`, and a Deployment replaces its pods all at once. Epic E2 asks for a canary in
10/50/100 steps, judged against the stable version from Prometheus, and for an automatic rollback.

**Decision.**

- **Argo Rollouts v1.8.3**, the upstream cluster install pinned by tag (`platform/rollouts`), applied by
  `make up` like Argo CD itself because the `Rollout` and `AnalysisTemplate` types must exist before
  Argo CD syncs the services. Argo CD manages everything else.
- **How a service opts in.** A `Rollout` with `workloadRef` to the service's own Deployment
  (`gitops/envs/local/services/rollouts/<service>.yaml`). The Deployment stays the single description of
  a pod and is shared with the pull request environment, which has no Rollouts; in the full profile
  it is patched to zero replicas, because the Rollout runs the pods. For another service: copy the
  file, list it in the services kustomization, add the one patch that zeroes its Deployment (both
  marked `canary` there). No other file changes; `make full-check` checks the result.
- **How traffic is split: by replicas, not by a router.** There is no ingress or mesh in the cluster
  (ADR 0021), and the Service already spreads requests over ready pods. `orders` runs 10 pods, so
  `setWeight` 10, 50 and 100 mean 1, 5 and 10 pods of the new version. The weights are approximate
  (kube-proxy balances connections, not requests), and a service needs about 10 replicas to get a 10% step;
  a Gateway API router is the way to exact weights at fewer pods and is not built here. To fit a laptop the
  orders pods request 10m CPU and 32Mi.
- **Steps.** 10%, analysis, 50%, analysis, 100%. A failed analysis aborts the Rollout: the new
  ReplicaSet goes to zero and the stable one keeps serving. The first revision of a Rollout has no
  steps to take, so a new cluster starts at once.
- **Metrics reach Prometheus through a collector.** The services send OTLP over gRPC; the full profile
  gets a Grafana Alloy that forwards metrics to a Prometheus (v3.5.0, six hours of retention, no storage)
  over OTLP/HTTP, in the `infrastructure` application. Traces are dropped there. Each pod puts its name
  in `OTEL_RESOURCE_ATTRIBUTES` (`k8s.pod.name`), and a ReplicaSet's pods are named
  `<rollout>-<pod template hash>-…`, so the analysis tells new from stable by pod name and the hashes the
  Rollout passes in. Metric names are the ones of the lite profile (`http_server_request_duration_seconds_*`).
- **The analysis** (`platform/rollouts/canary-vs-stable.yaml`, one `AnalysisTemplate` for every service).
  Measured four times, 20 s apart, after 60 s, over a 2 min window:

  | Measurement | Passes when | Failures allowed |
  |---|---|---|
  | `canary-has-traffic`: requests per second to the canary | at least 0.2 | 1 |
  | `canary-error-rate-vs-stable`: share of 5xx in the canary minus the same in stable | at most 0.05 | 0 |
  | `canary-p95-latency-vs-stable`: canary p95 minus 1.5 × stable p95 | at most 0.05 s | 1 |

  **Missing data is a failure.** Every condition starts with `len(result) == 1`, so an empty answer
  fails; the queries never default to zero (`or vector(0)`) and `full-check` rejects it. The error query
  adds zeros only for series that exist and have no 5xx, so "traffic without errors" is 0 and "no traffic"
  stays empty. A canary nobody called fails, and so does a stable version nobody called.
  `make evidence AC=m3-canary-no-traffic` runs it: it releases a healthy image while nothing calls
  `orders` and shows the run fails on `canary-has-traffic`, Prometheus has no request for the new pods
  (health checks are left out of the HTTP metrics), and the Rollout is aborted at the first step.
- **How the fault is injected.** A build tag. `services/orders/internal/adapters/httpapi/fault_on.go`
  (`-tags faultinject`) fails 30% of placing and reading orders with a 500 before anything is written, so a
  retry is safe; `fault_off.go` is the identity and is what every normal build compiles. The Dockerfile
  has `ARG GO_TAGS=` empty; only the evidence builds `recadia-orders:fault` with it. No manifest
  sets `FAULT_ERROR_RATE` or names the fault, and `full-check` fails if one does. A unit test shows a
  normal build ignores `FAULT_ERROR_RATE=1`. Health checks are not faulted: the bad version stays ready,
  as a real one would.
- **The record of a rollback.** The aborted Rollout keeps its message, and the failed `AnalysisRun`
  keeps every measurement with its value; the evidence prints both: the version (image and pod template
  hash), the step and the failed measurement.

**Consequences.**

- Every release of `orders` takes about 5 minutes and needs traffic: a release in a cluster nobody calls
  is aborted. That is the intent; a real environment has traffic, and the evidence brings its own.
- Argo CD shows the `services` application as Progressing during a release and Degraded after an abort,
  until the commit is reverted or fixed.
- `orders` costs nine more pods; the memory is not yet re-measured with the Rollouts controller,
  Prometheus and the collector ([local-platform](../operations/local-platform.md#memory-of-the-full-profile)).
- Transitions of an order are not faulted: city-sim does not retry them, so faulting them would make the
  rollback evidence depend on luck. A fault on every route is future work with a retrying client.
- `m3-gitops-sync` releases `courier-location` instead of `orders`, since it tests Argo CD and not the canary.
- Out of scope, as in the issue: feature flags, freeze windows, post-deploy predictions, canaries in the
  pull request environment.
