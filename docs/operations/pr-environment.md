# Pull request environment (kind)

Every service in `services/`, and the infrastructure it needs, on a throwaway Kubernetes cluster
built from the images of your checkout ([ADR 0019](../adr/0019-pr-environment-on-kind-with-kustomize.md)).
The lite profile is still the quick loop; this is the one that looks like a deployment.

```bash
make env-up      # kind cluster, images, manifests, migrations; waits until every deployment is ready
make env-check   # no cluster needed: every service has a manifest, probes, limits and a PDB
make env-down    # delete the cluster
```

Needs Docker, `kubectl` and Go (it builds a pinned `kind` into `bin/` and the pinned Atlas). `env-up`
is idempotent and builds the five images for the host's architecture, so the first run takes a few
minutes. `ENV_SKIP_BUILD=1` reuses the `recadia-<service>:env` images already built; `ENV_CLUSTER`
renames the cluster.

```bash
kubectl --context kind-recadia-env -n recadia get pods
kubectl --context kind-recadia-env -n recadia port-forward svc/city-view 8084:8080   # the map
SIM_URL=... scripts/sim.sh evening-smoke   # after a port-forward of svc/city-sim, as m2-env-sim does
```

## Read-only view for agents

The overlay also runs a Kubernetes MCP server (`k8s-mcp`) whose ServiceAccount can only `get`,
`list` and `watch` pods, logs, events and workloads in `recadia` ([ADR 0020](../adr/0020-kubernetes-mcp.md)).
`make env-mcp` port-forwards it to `http://127.0.0.1:8101/mcp`; how a runner connects is in the
[agents playbook](../playbook/agents.md#looking-at-the-test-city-kubernetes).

## Pull requests

`.github/workflows/env.yml` runs `make evidence AC=m2-env-up` (cluster up, every deployment ready,
migrated, up again, down) and `make evidence AC=m2-env-sim` (`evening-smoke` played by the
`city-sim` in the cluster, with the lite thresholds) on a standard GitHub-hosted runner, and
deletes the cluster in a last step that runs even when the others fail. The job has a 45-minute
limit; each evidence script also deletes its own cluster when it ends.

## Layout

| Path | What |
|---|---|
| `platform/k8s/base` | Plain Kustomize in two parts, `infrastructure/` and `services/`: one file per service and per infrastructure piece. No namespace, no cluster-specific value. The [full profile](local-platform.md#the-full-profile-k3d-and-argo-cd) reuses both parts |
| `platform/k8s/overlays/kind` | Namespace `recadia`, local images (`recadia-<service>:env`), never pulled |

Adding a service: a manifest in `base/services`, a line in `base/services/kustomization.yaml`, an
image entry in the overlay. `make env-check` (and so `m2-env-up`) fails until all three exist.

## Known limits

No observability stack, queue Redis, S3 or Mailpit in the cluster (nothing depends on them yet);
migrations run from outside the cluster; one node and one replica per service. See the ADR.
