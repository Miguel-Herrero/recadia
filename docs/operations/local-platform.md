# Local platform (lite profile)

The whole platform on a laptop, with no cloud account ([ADR 0001](../adr/0001-local-first.md)).

```bash
make up      # start and wait until every service is healthy (idempotent)
make ps      # services and health
make logs S=nats
make down    # stop, keep data
make reset   # stop and delete all data
```

`make up` first runs `make docker-check`, which fails at once with a hint if Docker is not
reachable, and warns if the Docker VM has less than 4 GiB.

Defaults come from `.env.example`. Copy it to `.env` to change ports or credentials; `.env` is
git-ignored. Every port is bound to `127.0.0.1`.

| Service | Image | Port(s) | Role |
|---|---|---|---|
| `mysql` | MySQL 8.4 (LTS) | 3306 | Transactional data; one schema per service |
| `redis-cache` | Valkey 9.2 | 6379 | Cache: **no persistence**, evicts least-recently-used keys at 128 MB |
| `redis-queue` | Valkey 9.2 | 6380 | asynq jobs: **append-only persistence**, **never evicts** (`noeviction`) |
| `nats` | NATS 2.15 with JetStream | 4222, monitor 8222 | Domain events |
| `s3` | SeaweedFS 4.58 | 8333 | S3-compatible object storage; bucket `recadia` created by `make up` |
| `lgtm` | grafana/otel-lgtm 0.44 | Grafana 3000, OTLP 4317/4318 | Grafana, Prometheus, Loki, Tempo and an OpenTelemetry Collector |
| `mailpit` | Mailpit 1.35 | SMTP 1025, UI 8025 | Catches every email sent locally |
| `alertmanager` | Alertmanager 0.28 | 9093 | Routes firing alerts to Mailpit and lists them as JSON ([below](#where-a-firing-alert-goes)) |
| `obs-mcp` | grafana/mcp-grafana 0.14 | 8100 (`/mcp`) | Read-only window on metrics, logs and traces for agents ([how to connect](../playbook/agents.md#reading-metrics-logs-and-traces)) |
| `log-shipper` | Grafana Alloy 1.12 | none | Sends every container's stdout to Loki; it mounts the Docker socket ([ADR 0018](../adr/0018-observability-mcp.md)) |

`make up` creates the Grafana service account of `obs-mcp` (a Viewer, never an admin) and keeps its
token in `platform/lite/.state/`, which git ignores. `make reset` deletes the account with Grafana's
data, and the next `make up` makes a new one.

## Services and alert rules

A second `make up` with nothing changed recreates no container. `platform/lite/build.sh` builds a
service's image only when the files of its build context changed (or the image is gone), because a
cached rebuild gives an image a new ID (measured in CI) and compose recreates a container whose
image ID moved. `make evidence AC=lite-up-idempotent` proves it.

Known limit: `build.sh` fingerprints a build context by file content and does not read
`.dockerignore`. A change to an ignored file therefore triggers a cached rebuild and recreates that
service, which is harmless but not minimal.

`make up` also builds and starts the services (compose profile `services`) once the infrastructure is
healthy and the migrations of every `services/*/migrations` are applied: today `orders`, on
<http://127.0.0.1:8080> (`/readyz`), gRPC on 9090 (`ORDERS_HTTP_PORT`, `ORDERS_GRPC_PORT`), and
`courier-location`, on <http://127.0.0.1:8081>, gRPC on 9091 (`COURIER_LOCATION_HTTP_PORT`,
`COURIER_LOCATION_GRPC_PORT`), and `dispatch`, on <http://127.0.0.1:8082>, gRPC on 9092
(`DISPATCH_HTTP_PORT`, `DISPATCH_GRPC_PORT`), and `city-sim`, on <http://127.0.0.1:8083>
(`CITY_SIM_HTTP_PORT`), which idles until a scenario is asked for: `make sim SCENARIO=<name>` plays one
against the services above and prints its verdict (`evening-smoke` takes about 3 minutes,
`dinner-peak` about 12; [city-sim](https://github.com/Miguel-Herrero/recadia/tree/main/services/city-sim)), and `city-view`,
on <http://127.0.0.1:8084> (`CITY_VIEW_HTTP_PORT`), a map of couriers and orders that moves while a
scenario plays: open it in a browser before `make sim SCENARIO=evening-smoke`
([ADR 0017](../adr/0017-city-view-service.md)). Its tiles come from the internet, so the map needs it;
the rest of the profile does not. `ops-gateway`, on <http://127.0.0.1:8085> (`OPS_GATEWAY_PORT`), is how
agents look at orders and dispatch ([how](../playbook/agents.md#looking-at-orders-and-dispatch-the-ops-gateway),
[ADR 0024](../adr/0024-ops-gateway.md)); `make up` creates its two MySQL accounts, one that only reads and
one that only adds to its audit log, whose passwords and masking key are in `.env.example`.
Orders left open by earlier runs compete with a new run for couriers and distort its first-offer times,
so the two sim evidence scripts refuse a running stack where dispatch still holds open orders: run
`make reset` first. A stack that is not running passes. `make sim` itself does not check.
Services share the database `recadia` unless one asks for
its own with a `migrations/lite-database` file (`dispatch` does: its tables would clash with those of
`orders`).
Adding a service is one entry in `platform/lite/compose.yaml` (build context, environment, health
check); its images are distroless, so the health check runs the binary (`/service healthcheck`).

The lite Prometheus loads every `platform/alerts/rules/*.yml` and evaluates it every 15 s, so an
alert can be watched at <http://127.0.0.1:3000/alerting/list>. A rule with a syntax error makes
`make up` fail. `make evidence AC=m1-service-down-end-to-end` stops orders and watches `ServiceDown`
fire (about 3 minutes) and resolve. `platform/lite/prometheus.yaml` is the image's own
configuration plus `rule_files`: compare it with the image when `grafana/otel-lgtm` is upgraded.

### Where a firing alert goes

The lite Prometheus sends every firing alert to `alertmanager`, which does two things:

- **A message a person can open.** One email per problem in one service (alerts are grouped by alert name
  and service, so three series of the same alert are one message) reaches Mailpit,
  <http://127.0.0.1:8025>, within about a minute. Subject and body give the alert, its severity, the service
  and the runbook link; when the alert resolves, a second message says `RESOLVED`. An alert that keeps
  firing unchanged is mailed again no sooner than one hour later.
- **A list a program can read.** The firing alerts as JSON: <http://127.0.0.1:9093/api/v2/alerts>
  (`ALERTMANAGER_PORT` changes the port), for example
  `curl -s 'http://127.0.0.1:9093/api/v2/alerts?active=true&silenced=false'`. Each item has `labels`
  (`alertname`, `severity`, `job` or `service`), `annotations` (`summary`, `runbook_url`), `startsAt` and
  `status`. This is where the triage agent starts. The API has no login and is bound to the loopback.

`platform/lite/alertmanager.yaml` holds the routing; `make evidence AC=m4-alert-routing` proves it (about
8 minutes: it ends by stopping `orders` and waiting for the real `ServiceDown`). Out of scope: paging, chat,
on-call rotations, and routing in the full profile, which has no Alertmanager yet. Alertmanager keeps its
state (silences, what it already sent) in a volume that `make reset` deletes.

`make incident NAME=<name>` breaks the running city on purpose, and `make incident-stop NAME=<name>`
mends it (`dispatch-down`, `bus-down`, `no-couriers`). Each run writes what was broken, when, and
which alert should fire to `~/.recadia/incident-truth`, outside the checkout
([seeded incidents](../reference/incident-catalog.md#seeded-incidents)).

`ServiceDown` is the one rule that is not loaded while `make up` starts: the monitoring stack
comes up minutes before the services, and the rule would fire for each of them. `make up` lays an
empty file over `service-down.rules.yml` (`platform/lite/.state/`, see
`platform/lite/service-down-gate.sh`), starts the services, waits up to 90 s for each to send
metrics, then loads the real rule. It does so also when a service failed to start, so that service
is reported. A second `make up` leaves a running rule alone. Prometheus is told to
reload through its HTTP endpoint, or with SIGHUP when the image does not offer it. Known limit: if
neither works, the monitoring container is restarted, which leaves a short gap in monitoring. `make evidence AC=lite-up-no-startup-alerts` proves it.

Every service also exports `service_start_time_seconds`, so an idle service (one that has counted
nothing yet) still sends metrics and `target_info`, and is not reported as down.

Valkey is the BSD-licensed fork of Redis; clients and commands are the same. SeaweedFS replaces
MinIO, whose community edition no longer publishes images ([ADR 0010](../adr/0010-local-object-storage.md)).

## Memory at idle

Measured by CI on every change to the profile (`make evidence AC=m0-lite-memory`, workflow `lite`),
after 60 s idle with no traffic:

| Service | linux/amd64 | linux/arm64 |
|---|---|---|
| `lgtm` (Grafana, Prometheus, Loki, Tempo, collector) | 452 MiB | 465 MiB |
| `mysql` | 425 MiB | 504 MiB |
| `s3` | 43 MiB | 54 MiB |
| `mailpit` | 7 MiB | 9 MiB |
| `redis-cache` | 4 MiB | 4 MiB |
| `redis-queue` | 4 MiB | 5 MiB |
| `nats` | 5 MiB | 7 MiB |
| `orders` | not measured | 6 MiB |
| **Total** | **940 MiB** (without `orders`) | **1055 MiB** |

With `alertmanager` added (CI run of `m0-lite-memory`, 2026-12-21, the whole stack with all services):
`alertmanager` 15 MiB, `lgtm` 487 MiB, `mysql` 456 MiB, `s3` 34 MiB, `log-shipper` 47 MiB, `mailpit` 10 MiB,
the five Recadia services 4 to 8 MiB each; **total 1106 MiB**. The table above predates it and
`log-shipper`, `obs-mcp` and the other services, so its totals are not comparable with this one.

The measurement includes the `services` profile, so it covers what `make up` runs. First measured on
2026-12-19 (PR #13); the arm64 column was re-measured locally with `orders` on 2026-12-20, and the
amd64 column is refreshed by the next CI run of the `lite` workflow. The services alone fit in a 2 GiB VM, but building images,
adapter tests (testcontainers) and the evidence that sends traffic run next to them: give the VM
8 GiB (see below).

The full profile (Kubernetes, Argo CD) is measured [below](#memory-of-the-full-profile).

## The full profile: k3d and Argo CD

A city that stays up and changes only through the repository ([ADR 0021](../adr/0021-full-profile-k3d-and-argo-cd.md)).

```bash
make up PROFILE=full      # k3d cluster "recadia-full", Argo CD, every service; waits until all is synced and healthy
make full-ps              # applications, their errors, pods (S=<service> adds logs)
make down PROFILE=full    # deletes the cluster and everything in it
```

`PROFILE` defaults to `lite`, which is unchanged. The full profile refuses a Docker host that is not
the `recadia` Colima profile (see below), because it keeps a cluster running. It needs about
10 minutes the first time (images, Argo CD, MySQL) and takes the `kubectl` context `k3d-recadia-full`,
without switching your current one.

- `make up` builds `recadia-<service>:full` from the checkout, loads it into the node, installs Argo CD
  (core: no UI, no login) and pushes `HEAD` to a git remote inside the cluster. **What is committed is what is
  deployed**: uncommitted changes are not, and `make up` warns about them.
- `gitops/envs/local` is the environment: `apps/` has one Argo CD application per concern, `infrastructure/`
  and `services/` are Kustomizations over `platform/k8s/base` (the base of the pull request environment).
  Applications sync on their own, prune and self-heal, so a change by hand in the cluster is undone.
- A release is a commit that changes an image tag in `gitops/envs/local/services/kustomization.yaml`. To
  watch Argo CD work: push a commit to `git://gitops-mirror.argocd.svc.cluster.local/recadia.git` (port-forward
  `svc/gitops-mirror` in namespace `argocd`) as `make evidence AC=m3-gitops-sync` does.
- Migrations run as Argo CD PreSync Jobs before the services are applied. A new `services/<s>/migrations`
  needs its ConfigMap and Job in `gitops/envs/local/services`: `make full-check` fails until it has them.
- `make evidence AC=m3-full-up` plays `evening-smoke` in the cluster; `make evidence AC=m3-gitops-sync`
  changes an image through git and a replica count by hand. `FULL_KEEP=1` keeps the cluster after either.
- The MySQL password is a Secret made by `make up` from `.env.example`; it is the one thing not in git.
- `orders` is released as a canary ([ADR 0022](../adr/0022-canary-releases-with-argo-rollouts.md)): 10 pods, a
  new image goes to 1, then 5, then 10, and each step waits for an analysis of errors and latency against the
  stable version in the cluster's Prometheus. It takes about 5 minutes and **needs traffic**: an uncalled
  canary is aborted. Watch it with `kubectl --context k3d-recadia-full -n recadia get rollout orders -w`
  and `get analysisrun`; after an abort the Rollout's message and the failed run say which measurement failed.
  `make evidence AC=m3-canary-promotes` and `AC=m3-canary-rollback` (a test image with an injected fault, built
  with `--build-arg GO_TAGS=faultinject`) prove both outcomes, and `AC=m3-canary-no-traffic` shows an uncalled
  canary is stopped. Another service joins by following the comment
  in `gitops/envs/local/services/rollouts/orders.yaml`.

### Memory of the full profile

Measured with `make full-memory` on 2026-12-21 (linux/arm64, Colima VM with 7.7 GiB), about 4 minutes
after `make up PROFILE=full` finished, with no traffic:

| What | Memory |
|---|---|
| The whole node container (k3s, containerd, every pod, page cache): what the Docker VM sees | **1.8 GiB** |
| Pods, working set, total | about 0.8 GiB |
| of which `mysql` | 485 MiB |
| of which Argo CD (controller 115, repo server 35, ApplicationSet controller 20, Redis 4, git remote 1) | 175 MiB |
| of which the services (`city-sim` 18, `city-view` 19, `courier-location` 25, `dispatch` 23, `orders` about 25: it restarted during the measurement and had no figure yet) | about 110 MiB |
| of which `nats`, `redis-cache` | 10 MiB |
| of which k3s add-ons (CoreDNS, local-path provisioner, metrics server) | 41 MiB |

Plan for **2 GiB of the Docker VM for the cluster itself**, so the 8 GiB `recadia` VM of the Docker section
fits the full profile with room for image builds; the lite profile must not run next to it (about 1 GiB
more). The migration Jobs add a few tens of MiB for under a minute. Not measured: linux/amd64, under
load (`evening-smoke` running) and with the observability stack, which the cluster does not have.
Since ADR 0022 the cluster also runs Argo Rollouts, a Prometheus, a collector and nine more `orders` pods;
that is **not yet measured**, so expect more than the table says (budgeted at roughly 0.4 GiB more).

## Docker on macOS

Use a Colima profile only for Recadia, apart from any VM used for other work. Restarting or
deleting it then never affects other containers:

```bash
brew install colima docker docker-compose docker-buildx
colima start recadia --cpu 4 --memory 8 --disk 60 --vm-type vz --mount-type virtiofs
docker context use colima    # colima start switches the global context; switch back if you had another
export DOCKER_HOST="unix://$HOME/.colima/recadia/docker.sock"   # in the shell you use for Recadia
make up
```

- `DOCKER_HOST` reaches compose and testcontainers alike; a Docker context does not reach every tool.
- Building images locally (`docker buildx build platform/template/service`) needs the buildx plugin:
  Homebrew installs it, and Docker finds it once `~/.docker/config.json` has
  `"cliPluginsExtraDirs": ["/opt/homebrew/lib/docker/cli-plugins"]`. CI builds images anyway.
- If `colima status recadia` says `Running` but Docker does not answer, the host agent that
  forwards the socket and ports has died while the VM lives on: `colima restart recadia`. That is
  safe here, because nothing else runs in this VM.
- Stop it when you are done: `colima stop recadia`.

### Disk space

A Colima VM's disk is a file on the Mac that grows as Docker pulls and builds, and does not shrink
when Docker deletes something: the space only comes back when the VM's filesystems are trimmed.
Agent runs build images often, so the `recadia` profile fills up faster than it looks from
`docker system df`. On 2026-12-20 the Mac's disk filled up completely; one VM was left failing
inside until restarted.

```bash
make docker-clean
```

It deletes the build cache and dangling images, keeps containers, volumes and tagged images,
and trims the VM's disks. On macOS it refuses any `DOCKER_HOST` other than the `recadia` profile's
socket, because the build cache is the whole daemon's. Run it after a batch of agent runs.

## Dashboards

The lite Grafana (<http://localhost:3000>, no login) provisions the generated dashboards from
`platform/observability/grafana/dashboards` into the **Recadia** folder. **Service RED** shows rate,
errors and duration per HTTP route and per consumer for the service picked in **Service**. They are
read-only in Grafana: change the Go code and run `make dashboards`. Alerts and their runbooks are
described in [Runbooks](../runbooks/index.md).
