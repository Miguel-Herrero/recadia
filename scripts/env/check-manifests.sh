#!/usr/bin/env bash
# Checks the Kubernetes manifests without a cluster:
#   - every directory in services/ with a Dockerfile has a manifest in platform/k8s/base/services,
#     listed in its kustomization, and an image entry in the kind overlay (so a new service cannot be
#     left out); the gitops/ environment is checked by scripts/full/check.sh;
#   - both the base and the overlay render with Kustomize;
#   - every Deployment has a readiness probe, resource requests and limits, and a PodDisruptionBudget.
# Usage: scripts/env/check-manifests.sh
set -euo pipefail
root="$(cd "$(dirname "$0")/../.." && pwd)"
base="$root/platform/k8s/base"
overlay="$root/platform/k8s/overlays/kind"
fail=0
bad() { echo "check-manifests: $1" >&2; fail=1; }

for dir in "$root"/services/*/; do
  [[ -f "$dir/Dockerfile" ]] || continue
  s="$(basename "$dir")"
  [[ -f "$base/services/$s.yaml" ]] || bad "services/$s has no platform/k8s/base/services/$s.yaml"
  grep -qxE "  - $s\.yaml" "$base/services/kustomization.yaml" || bad "$s.yaml is not listed in platform/k8s/base/services/kustomization.yaml"
  grep -q "recadia/$s," "$overlay/kustomization.yaml" || bad "no image entry for $s in platform/k8s/overlays/kind/kustomization.yaml"
  echo "  $s: manifest, kustomization entry, image entry"
done

command -v kubectl >/dev/null || { echo "check-manifests: kubectl is required to render the manifests" >&2; exit 1; }
rendered_base="$(kubectl kustomize "$base")" || { bad "the base does not render"; rendered_base=""; }
rendered="$(kubectl kustomize "$overlay")" || { bad "the kind overlay does not render"; rendered=""; }

count() { grep -cE "$1" <<<"$2" || true; }
deploys=$(count '^kind: Deployment$' "$rendered")
echo "  rendered: $deploys deployments"
[[ "$deploys" -ge 1 ]] || bad "the overlay renders no Deployment"
[[ "$(count '^kind: PodDisruptionBudget$' "$rendered")" -eq "$deploys" ]] || bad "every Deployment needs a PodDisruptionBudget"
[[ "$(count '^ *readinessProbe:' "$rendered")" -eq "$deploys" ]] || bad "every Deployment needs a readiness probe on its one container"
[[ "$(count '^ *requests:' "$rendered")" -eq "$deploys" ]] || bad "every Deployment needs resource requests"
[[ "$(count '^ *limits:' "$rendered")" -eq "$deploys" ]] || bad "every Deployment needs resource limits"
# The base must stay usable by something else than kind: no local image, no namespace.
if grep -qE 'image: recadia-|^ *namespace:' <<<"$rendered_base"; then bad "the base holds a cluster-specific value (local image or namespace)"; fi
[[ "$(count 'imagePullPolicy: IfNotPresent' "$rendered")" -eq "$deploys" ]] || bad "the overlay must set imagePullPolicy IfNotPresent on every Deployment (the images are only on the nodes)"
grep -q 'image: recadia-.*:env' <<<"$rendered" || bad "the overlay does not point images at the local ones"

[[ $fail -eq 0 ]] || exit 1
echo "check-manifests: every service has a manifest; base and overlay render; probes, resources and PDBs present"
