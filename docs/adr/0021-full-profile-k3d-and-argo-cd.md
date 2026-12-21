# 0021. The full profile: k3d, Argo CD core, and an environment folder in `gitops/`

**Context.** The lite profile is Docker Compose and the pull request environment ([ADR 0019](0019-pr-environment-on-kind-with-kustomize.md))
lives for one CI job. The playbook says "merge is the deploy" through GitOps; nothing yet runs a
city that stays up and changes only through the repository. ADR 0019 left migrations outside the
cluster and said Argo CD would need them as a pre-sync Job.

**Decision.**

- **k3d, one server node.** `make up PROFILE=full` creates the cluster `recadia-full` with k3d
  (built by `go install` from a pinned module version, like kind) running a pinned k3s image. Traefik,
  the service load balancer and k3d's own load balancer are off: nothing is reached from outside
  (ingress with TLS is out of scope), and each would cost memory. k3d over kind because the cluster is
  meant to stay up: k3s is lighter and its local-path storage gives the git remote a volume. The
  cluster must run on the `recadia` Colima profile; `up.sh` refuses another Docker host on macOS.
- **Argo CD v3.3.0, "core" install.** Installed by Kustomize from the upstream `core-install` at a
  version tag (`platform/argocd`), plus a `default` AppProject and a random `server.secretkey`, which
  the missing API server would have created. Core has the application controller, repo server, Redis
  and the ApplicationSet controller; no API server, UI, Dex or login, which saves memory and removes
  credentials. Argo CD is the only thing that writes to `recadia`: `kubectl apply` is used for Argo CD
  itself, one root Application and the MySQL Secret, nothing else. Argo CD is told to build Kustomize
  with `--load-restrictor LoadRestrictionsNone` so that an environment can include the SQL files of
  `services/*/migrations`, and to poll the repository every 30 s.
- **How images reach the cluster.** Pull request builds are never pushed to the registry, so
  `make up` builds `recadia-<service>:full` from the checkout and imports it into the node
  (`k3d image import`); the environment pins `newTag` and sets `imagePullPolicy: IfNotPresent`. A
  release is a change of that tag in `gitops/`. Registry images by digest, and signature checks, belong
  to the next step (Rollouts and post-deploy checks), not here. Re-running `make up` after changing
  code rebuilds the image under the same tag, so a running pod keeps the old one until its tag changes
  or it restarts: that is the GitOps behaviour, not a bug.
- **The environment's git remote is inside the cluster.** `gitops-mirror` is a `git daemon` (in the Argo
  CD image, which already has git) with a volume. `make up` pushes `HEAD` of the checkout to it and
  Argo CD reads `git://gitops-mirror.argocd.svc.cluster.local/recadia.git`, branch `main`. So a laptop
  needs no GitHub credential, a branch can be deployed before it is merged, and the evidence can commit
  to the remote without touching GitHub. What is committed is what is deployed; uncommitted changes are
  not (a warning says so). Anyone who can reach the cluster can push to it: acceptable for a laptop
  city holding no secrets. A cloud environment gets its own folder pointing at GitHub.
- **Layout of `gitops/`.** `bootstrap/local.yaml` is the root Application. `envs/local/apps/` holds one
  Application per concern (`infrastructure`, `services`): an app of apps, one folder per environment.
  `envs/local/infrastructure` and `envs/local/services` are Kustomizations over the same
  `platform/k8s/base` the pull request environment uses, which is now split into `infrastructure/` and
  `services/` so that migrations can run between them. Applications sync automatically with prune and
  self-heal: a change made by hand is put back.
- **Migrations are PreSync hooks.** In the `services` Application each `services/<s>/migrations` has a
  generated ConfigMap with its files and a Job running Atlas (`arigaio/atlas`, same version as the CLI
  in the Makefile), both PreSync hooks. Argo CD runs them to completion before it applies any Deployment,
  so a service is rolled out only after the schema in the same revision is applied; an init container
  waits for MySQL and creates the database. Atlas applies only what is missing, so running it on every
  sync is harmless. MySQL is in the other Application, which is why the Job waits instead of relying on
  ordering. `scripts/full/check.sh` fails when a service's migrations, or a file in them, are missing.
- **Pins and Renovate.** Every image and chart is pinned by version: the Argo CD tag (Kustomize `?ref=`,
  and the image of the git remote, which `check.sh` requires to be the same), k3s and k3d (annotated
  variables in `platform/full/full.mk`), the Atlas and MySQL images in the manifests. `renovate.json`
  reads the Kustomize and Kubernetes manifests under `platform/` and `gitops/`, the annotated variables,
  and groups the two Argo CD references into one pull request. Digests are not pinned yet. Not verified
  against a Renovate run.

**Consequences.**

- The MySQL password is a Secret created by `make up` from `.env.example`'s laptop-only value and is the
  only thing outside git; External Secrets replaces it later.
- One node and one replica per service, as in ADR 0019; no NetworkPolicies, no Kyverno, no observability
  stack in the cluster. The lite profile still proves metrics and alerts.
- Each environment has its own `images` entries to maintain; `check.sh` fails when a service has none.
- The remote's volume is not backed up: `make up` pushes again, so losing it costs nothing.
- Memory is measured in [local-platform](../operations/local-platform.md#memory-of-the-full-profile).
