#!/usr/bin/env bash
# AC: a change committed to gitops/ (a service's image) reaches the full profile's cluster through Argo CD alone, without any kubectl apply, and a change made by hand in the cluster is put back by Argo CD.
set -euo pipefail
cluster="${FULL_CLUSTER:-recadia-full}"
ctx="k3d-$cluster"
ns=recadia
port="${FULL_MIRROR_PORT:-19419}"
work="$(mktemp -d)"
pf_pid=""
k() { kubectl --context "$ctx" -n "$ns" "$@"; }
cleanup() {
  status=$?
  if [[ $status -ne 0 ]]; then
    kubectl --context "$ctx" -n argocd get applications >&2 || true
    k get pods -o wide >&2 || true
  fi
  [[ -z "$pf_pid" ]] || kill "$pf_pid" 2>/dev/null || true
  rm -rf "$work"
  [[ "${FULL_KEEP:-}" == 1 ]] || make --no-print-directory down PROFILE=full >/dev/null 2>&1 || true
}
trap cleanup EXIT

# wait_for <seconds> <description> <command...>: polls until the command succeeds.
wait_for() {
  local limit=$1 what=$2; shift 2
  local deadline=$((SECONDS + limit))
  until "$@"; do
    (( SECONDS < deadline )) || { echo "  timed out waiting for: $what" >&2; return 1; }
    sleep 3
  done
  echo "  $what"
}

echo "1) the full profile is up:"
make --no-print-directory up PROFILE=full >/dev/null
echo "  ready"

echo
# courier-location, not orders: orders is released as a canary since ADR 0022, which takes minutes
# and needs traffic (m3-canary-promotes proves that). This is about Argo CD alone.
svc=courier-location
echo "2) a commit to gitops/ changes the image of $svc, and the cluster follows:"
before=$(k get deployment "$svc" -o jsonpath='{.spec.template.spec.containers[0].image}')
echo "  $svc runs $before"
# The same image under another tag, on the node: a release is a change of tag in git.
docker tag "recadia-$svc:full" "recadia-$svc:sync-check"
make --no-print-directory full-load IMAGE="recadia-$svc:sync-check" >/dev/null
kubectl --context "$ctx" -n argocd port-forward svc/gitops-mirror "$port:9418" >/dev/null 2>&1 &
pf_pid=$!
for _ in $(seq 1 30); do git ls-remote "git://127.0.0.1:$port/recadia.git" >/dev/null 2>&1 && break; sleep 1; done
git clone -q "git://127.0.0.1:$port/recadia.git" "$work/repo"
f=gitops/envs/local/services/kustomization.yaml
sed -i.bak "/recadia\/$svc,/s/newTag: full/newTag: sync-check/" "$work/repo/$f"
rm "$work/repo/$f.bak"
git -C "$work/repo" diff --stat
git -C "$work/repo" -c user.name=evidence -c user.email=evidence@example.invalid commit -q -am "chore: release $svc as sync-check"
git -C "$work/repo" push -q "git://127.0.0.1:$port/recadia.git" HEAD:refs/heads/main
kill "$pf_pid"; pf_pid=""
svc_image() { [[ "$(k get deployment "$svc" -o jsonpath='{.spec.template.spec.containers[0].image}')" == "recadia-$svc:sync-check" ]]; }
wait_for 300 "Argo CD rolled $svc out with recadia-$svc:sync-check" svc_image
rolled() { k rollout status "deployment/$svc" --timeout=5s >/dev/null 2>&1; }
wait_for 120 "$svc is ready on the new image" rolled
managers=$(k get deployment "$svc" -o jsonpath='{.metadata.managedFields[*].manager}')
echo "  field managers of the Deployment: $managers"
! grep -q kubectl <<<"$managers" || { echo "  something other than Argo CD wrote the Deployment"; exit 1; }

echo
echo "3) a change by hand is put back by Argo CD:"
k patch deployment/city-view -p '{"spec":{"replicas":3}}' >/dev/null
echo "  city-view scaled to $(k get deployment city-view -o jsonpath='{.spec.replicas}') by hand"
replicas_back() { [[ "$(k get deployment city-view -o jsonpath='{.spec.replicas}')" == 1 ]]; }
wait_for 180 "replicas of city-view are back to 1" replicas_back
k delete service city-view >/dev/null
echo "  service city-view deleted by hand"
service_back() { k get service city-view >/dev/null 2>&1; }
wait_for 180 "service city-view is back" service_back

echo
echo "4) every application is synced and healthy again:"
settled() {
  local s; s=$(kubectl --context "$ctx" -n argocd get applications -o jsonpath='{range .items[*]}{.status.sync.status}{" "}{.status.health.status}{"\n"}{end}')
  [[ -n "$s" ]] && ! grep -qvE '^Synced Healthy$' <<<"$s"
}
wait_for 300 "all applications Synced Healthy" settled
kubectl --context "$ctx" -n argocd get applications
