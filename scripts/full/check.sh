#!/usr/bin/env bash
# Checks the full profile's configuration without a cluster (ADR 0021):
#   - every service in services/ has an image entry in gitops/envs/local/services;
#   - every services/<s>/migrations has its ConfigMap (every file in it) and its Job, both PreSync
#     hooks, and the Job migrates the database that service uses;
#   - every folder an Argo CD application points to exists and renders, and the applications sync
#     automatically with pruning and self-healing;
#   - no image is unpinned (no latest, no main) and nothing in the environment pulls from a registry;
#   - the Argo CD tag of the install and the image of the git remote are the same version.
# Usage: scripts/full/check.sh
set -euo pipefail
root="$(cd "$(dirname "$0")/../.." && pwd)"
env_dir="$root/gitops/envs/local"
fail=0
bad() { echo "full-check: $1" >&2; fail=1; }
command -v kubectl >/dev/null || { echo "full-check: kubectl is required to render the manifests" >&2; exit 1; }

render() { kubectl kustomize --load-restrictor LoadRestrictionsNone "$1" 2>&1; }

svc_kustomization="$env_dir/services/kustomization.yaml"
rendered_services="$(render "$env_dir/services")" || { bad "gitops/envs/local/services does not render: $rendered_services"; rendered_services=""; }
rendered_infra="$(render "$env_dir/infrastructure")" || { bad "gitops/envs/local/infrastructure does not render: $rendered_infra"; rendered_infra=""; }

for dir in "$root"/services/*/; do
  s="$(basename "$dir")"
  if [[ -f "$dir/Dockerfile" ]]; then
    grep -q "recadia/$s," "$svc_kustomization" || bad "no image entry for $s in gitops/envs/local/services/kustomization.yaml"
    grep -qE "^kind: Deployment\$" <<<"$rendered_services" && grep -q "image: recadia-$s:" <<<"$rendered_services" || bad "the rendered environment does not run recadia-$s"
  fi
  mig="$dir/migrations"
  [[ -d "$mig" ]] || continue
  grep -q "name: migrations-$s\$" "$svc_kustomization" || bad "no ConfigMap migrations-$s in gitops/envs/local/services/kustomization.yaml"
  for f in "$mig"/*; do
    [[ -f "$f" ]] || continue
    n="$(basename "$f")"
    [[ "$n" == lite-database ]] && continue
    grep -qF "services/$s/migrations/$n" "$svc_kustomization" || bad "services/$s/migrations/$n is not in the ConfigMap migrations-$s"
  done
  job="$env_dir/services/migrations/$s.yaml"
  [[ -f "$job" ]] || { bad "no Job in gitops/envs/local/services/migrations/$s.yaml"; continue; }
  grep -q "migrations/$s.yaml" "$svc_kustomization" || bad "migrations/$s.yaml is not listed in gitops/envs/local/services/kustomization.yaml"
  db=recadia
  [[ -f "$mig/lite-database" ]] && db="$(tr -d '[:space:]' <"$mig/lite-database")"
  grep -qE "@mysql:3306/$db\$" "$job" || bad "the Job migrate-$s does not migrate the database $db"
  grep -qE "name: DATABASE, value: $db\}\$" "$job" || bad "the Job migrate-$s does not create the database $db"
  grep -q "configMap: {name: migrations-$s}" "$job" || bad "the Job migrate-$s does not mount the ConfigMap migrations-$s"
  # Hooks, by what Kustomize renders: the Job and the ConfigMap both run in PreSync.
  hooks="$(awk -v s="$s" '
    /^---$/ {kind=""; name=""; hook=0}
    /^kind: / {kind=$2}
    $1 == "name:" && name == "" {name=$2}
    /argocd.argoproj.io\/hook: PreSync/ {hook=1}
    hook && ((kind=="Job" && name=="migrate-" s) || (kind=="ConfigMap" && name=="migrations-" s)) {seen[kind]=1}
    END {print (seen["Job"] && seen["ConfigMap"]) ? "yes" : "no"}' <<<"$rendered_services")"
  [[ "$hooks" == yes ]] || bad "the Job migrate-$s and the ConfigMap migrations-$s are not both PreSync hooks in the rendered environment"
  echo "  $s: migrations in a ConfigMap and a PreSync Job on database $db"
done

# Pins: nothing floats, and the environment never pulls a service image from a registry.
for what in services infrastructure; do
  out="$rendered_services"; [[ $what == infrastructure ]] && out="$rendered_infra"
  if grep -qE 'image: [^ ]*:(latest|main)$|image: [^: ]+$' <<<"$out"; then bad "an image in the rendered $what is unpinned (latest, main or no tag)"; fi
done
if grep -q 'image: ghcr.io/' <<<"$rendered_services"; then bad "the rendered services still pull an image from the registry"; fi
deploys=$(grep -cE '^kind: Deployment$' <<<"$rendered_services" || true)
[[ "$(grep -cE 'imagePullPolicy: IfNotPresent' <<<"$rendered_services" || true)" -ge "$deploys" ]] || bad "every service Deployment must set imagePullPolicy IfNotPresent (the images are only on the node)"
echo "  rendered: $deploys service deployments, images pinned"

# Applications.
repo="$(sed -n 's/^ *repoURL: //p' "$root/gitops/bootstrap/local.yaml")"
for f in "$root/gitops/bootstrap/local.yaml" "$env_dir"/apps/*.yaml; do
  rel="${f#"$root"/}"
  [[ "$(sed -n 's/^ *repoURL: //p' "$f")" == "$repo" ]] || bad "$rel has another repoURL than gitops/bootstrap/local.yaml"
  path="$(sed -n 's/^ *path: //p' "$f")"
  [[ -d "$root/$path" ]] || bad "$rel points at $path, which does not exist"
  grep -qE 'automated: \{prune: true, selfHeal: true\}' "$f" || bad "$rel must sync automatically with prune and selfHeal"
  grep -qE 'targetRevision: main$' "$f" || bad "$rel must follow main of the environment's remote"
done
echo "  applications: root plus $(find "$env_dir/apps" -name '*.yaml' | wc -l | tr -d ' ') in gitops/envs/local/apps, all automated with prune and self-heal"

# Argo CD: one version in the install and in the git remote.
tag="$(sed -n 's/.*argo-cd\/manifests\/core-install?ref=\(v[0-9][0-9.]*\)$/\1/p' "$root/platform/argocd/kustomization.yaml")"
mirror_tag="$(sed -n 's/.*image: quay.io\/argoproj\/argocd:\(v[0-9][0-9.]*\)$/\1/p' "$root/platform/argocd/gitops-mirror.yaml")"
[[ -n "$tag" ]] || bad "platform/argocd/kustomization.yaml does not pin the Argo CD install to a version tag"
[[ "$tag" == "$mirror_tag" ]] || bad "Argo CD is $tag in platform/argocd/kustomization.yaml but $mirror_tag in gitops-mirror.yaml"
echo "  Argo CD $tag in the install and in the git remote"

# Canary releases (ADR 0022).
for f in "$env_dir"/services/rollouts/*.yaml; do
  [[ -f "$f" ]] || continue
  rel="${f#"$root"/}"
  s="$(sed -n 's/^  name: //p' "$f" | head -1)"
  grep -q "rollouts/$s.yaml" "$svc_kustomization" || bad "$rel is not listed in gitops/envs/local/services/kustomization.yaml"
  grep -qE '^ +workloadRef:' "$f" && grep -qE "^ +name: $s\$" "$f" || bad "$rel must run the Deployment $s through workloadRef"
  grep -qE 'setWeight: 10$' "$f" && grep -qE 'setWeight: 50$' "$f" && grep -qE 'setWeight: 100$' "$f" || bad "$rel must go out in 10, 50 and 100 percent steps"
  [[ "$(grep -c 'templateName: canary-vs-stable' "$f")" -ge 2 ]] || bad "$rel must gate the 10 and the 50 percent steps on the canary-vs-stable analysis"
  # Argo CD would put the Deployment's replicas back otherwise: the Rollout runs the pods.
  grep -qE "target: \{kind: Deployment, name: $s\}" "$svc_kustomization" || bad "no patch of the Deployment $s in the services kustomization (it must have zero replicas)"
  echo "  $s: canary Rollout in 10/50/100 steps, each gated on canary-vs-stable"
done
grep -q '^kind: Rollout$' <<<"$rendered_services" || bad "the rendered services contain no Rollout"
grep -q '^kind: AnalysisTemplate$' <<<"$rendered_services" || bad "the rendered services contain no AnalysisTemplate"
analysis="$root/platform/rollouts/canary-vs-stable.yaml"
if grep -qE 'vector\(0\)' "$analysis"; then bad "platform/rollouts/canary-vs-stable.yaml uses vector(0): missing data must fail the analysis, not read as zero"; fi
for m in canary-has-traffic canary-error-rate-vs-stable canary-p95-latency-vs-stable; do
  grep -q "name: $m\$" "$analysis" || bad "platform/rollouts/canary-vs-stable.yaml has no metric $m"
done
grep -qE 'successCondition: "len\(result\) == 1 &&' "$analysis" || bad "the analysis must require a result (len(result) == 1): an empty one is not a pass"
# The fault cannot be switched on from the repository: no manifest sets it, and no Dockerfile builds it by default.
if grep -rqE 'FAULT_ERROR_RATE|faultinject' "$root/gitops" "$root/platform/k8s" "$root/platform/full" "$root/platform/rollouts"; then
  bad "a manifest in gitops/ or platform/ refers to the injected fault (ADR 0022)"
fi
if grep -rE '^ARG GO_TAGS=.+' "$root"/services/*/Dockerfile >/dev/null 2>&1; then bad "a Dockerfile defaults GO_TAGS to something: only the evidence builds the fault image"; fi
if grep -nE 'GO_TAGS' "$root/scripts/full/up.sh" >/dev/null; then bad "scripts/full/up.sh builds with GO_TAGS: the fault is only for the canary evidence"; fi

[[ $fail -eq 0 ]] || exit 1
echo "full-check: every service and migration is in gitops/envs/local; applications automated; versions pinned"
