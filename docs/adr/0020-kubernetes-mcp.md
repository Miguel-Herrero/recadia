# 0020. A read-only Kubernetes MCP server in the pull request environment

**Context.** [ADR 0009](0009-agent-access-through-tools.md) says agents look at a system through a
tool with its own read-only identity. [ADR 0018](0018-observability-mcp.md) did that for metrics,
logs and traces; nothing did it for what Kubernetes knows (which pods run, which restart, what they
printed, what the cluster says about them). The environment of [ADR 0019](0019-pr-environment-on-kind-with-kustomize.md)
is where that is needed.

**Decision.**
- **Server:** `containers/kubernetes-mcp-server` (Apache-2.0, Red Hat and community, multi-arch),
  version **v0.2.0**, pinned as `quay.io/containers/kubernetes_mcp_server:v0.2.0` in
  `platform/k8s/overlays/kind/k8s-mcp.yaml`. Off the shelf, no code of ours. It is the version the
  evidence ran against. It is a Go binary that talks to the API server directly, with no `kubectl`
  or shell in the image.
- **Where:** a Deployment in the namespace `recadia` of the kind overlay, not in the base: it exists
  to look at the throwaway environment and must not follow the base to a real cluster. Streamable
  HTTP on port 8080, as the Service `k8s-mcp`; it is not exposed outside the cluster.
- **Identity:** the ServiceAccount `k8s-mcp`, bound by a **Role** (not a ClusterRole) in `recadia`:
  `get`, `list` and `watch` on pods, pod logs, events, services, endpoints, Deployments, ReplicaSets,
  StatefulSets, DaemonSets, Jobs, CronJobs and PodDisruptionBudgets. Nothing else: no Secret, no
  ConfigMap, no `pods/exec`, no write verb, nothing outside the namespace.
- **Writes are refused twice.** The server runs with `read_only` and `disable_destructive`, so it
  offers no write tool. That is a convenience; the Role is what stops a write.
  `m2-k8s-mcp-no-write` proves it by asking the API server, as the ServiceAccount, to exec, delete,
  scale, patch and read a Secret (`kubectl auth can-i` and the real call, both 403), and by running a
  second server without the read-only switches whose write tools Kubernetes refuses.
- **Connecting:** `kubectl port-forward` to the Service, bound to 127.0.0.1, then the MCP URL
  ([how](../playbook/agents.md#looking-at-the-test-city-kubernetes)). The endpoint has no login of
  its own: reaching it takes a kubeconfig that may port-forward in `recadia`, which is the access the
  person or runner already has to the cluster.

**Consequences.**
- One identity for every agent, as with ADR 0018. Per-agent identities, and the builder's access to
  the server, are separate issues; no existing contract changes.
- The environment's cluster is created by the job and its kubeconfig is the runner's. In a shared
  cluster (M3) the Role and binding come with the namespace's own provisioning, and the port-forward
  is replaced by something that authenticates the caller.
- Logs can contain whatever a service prints, and an agent can read all of them. Nothing here
  checks that a service logs no secret.
- ConfigMaps are left out because they sometimes hold credentials; a pod's environment shows through
  `pods_get` as spec, so a literal secret placed in a manifest is visible. Secrets are referenced,
  never inlined ([Definition of Done](../playbook/definition-of-done.md)).
- Upgrading is a version bump in one line; both evidence scripts check the tools and the refusals
  again. The tool names are the server's, not ours, and can change between versions. The server
  tracks `latest` quickly: v0.2.0 was the newest tagged release when this was written.
- The image comes from quay.io at run time (the other images are built from the checkout); a pull
  failure fails `env-up`, with the pod's events in the output.
