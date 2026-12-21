#!/usr/bin/env bash
# AC: a new, healthy image of orders committed to gitops/ goes out in 10%, 50% and 100% steps, each gated on a canary vs stable analysis of error rate and latency, and reaches 100% without anyone acting.
set -euo pipefail
cluster="${FULL_CLUSTER:-recadia-full}"
ctx="k3d-$cluster"
ns=recadia
work="$(mktemp -d)"
k() { kubectl --context "$ctx" -n "$ns" "$@"; }
# shellcheck source=../full/canary-lib.sh
source "$(dirname "$0")/../full/canary-lib.sh"
cleanup() {
  status=$?
  if [[ $status -ne 0 ]]; then
    echo "--- the Rollout, its analysis runs and the pods (the script failed)" >&2
    k get rollout orders -o yaml >&2 || true
    k get analysisrun -o yaml >&2 || true
    k get pods -l app.kubernetes.io/name=orders -o wide >&2 || true
  fi
  stop_load
  rm -rf "$work"
  [[ "${FULL_KEEP:-}" == 1 ]] || make --no-print-directory down PROFILE=full >/dev/null 2>&1 || true
}
trap cleanup EXIT

echo "1) the full profile is up, and orders runs as a Rollout of 10 pods:"
make --no-print-directory up PROFILE=full >/dev/null
settled() { [[ "$(rollout_field '{.status.phase}')" == Healthy ]]; }
wait_for 300 "the Rollout of orders is Healthy" settled
[[ "$(rollout_field '{.spec.replicas}')" == 10 ]]
before=$(rollout_field '{.status.currentPodHash}')
stable_image=$(k get deployment orders -o jsonpath='{.spec.template.spec.containers[0].image}')
echo "  stable version: $stable_image (pod template $before)"
start_load

echo
echo "2) a healthy new image is committed to gitops/ (the only action):"
# The same image under another tag, on the node: a release is a change of tag in git.
docker tag recadia-orders:full recadia-orders:canary-ok
make --no-print-directory full-load IMAGE=recadia-orders:canary-ok >/dev/null
release_orders canary-ok

echo
echo "3) it goes out in steps and reaches everyone, with nobody acting (about 6 minutes):"
seen=""
last=""
deadline=$((SECONDS + 900))
while :; do
  hash=$(rollout_field '{.status.currentPodHash}')
  phase=$(rollout_field '{.status.phase}')
  if [[ -n "$hash" && "$hash" != "$before" ]]; then
    n=$(new_rs_replicas "$hash")
    now="new version: $n pods, step $(rollout_field '{.status.currentStepIndex}'), $phase"
    [[ "$now" == "$last" ]] || { echo "  $now"; last="$now"; }
    seen+=" $n"
    if [[ "$phase" == Healthy && "$(rollout_field '{.status.stableRS}')" == "$hash" ]]; then break; fi
    [[ "$phase" != Degraded ]] || { echo "  the Rollout was aborted"; exit 1; }
  fi
  (( SECONDS < deadline )) || { echo "  timed out: the new version did not reach everyone"; exit 1; }
  sleep 2
done
new_hash=$hash
for n in 1 5 10; do
  grep -qw "$n" <<<"$seen" || { echo "  the new version was never seen on exactly $n pods of 10"; exit 1; }
done
echo "  the new version was seen on 1, 5 and 10 pods of 10: the 10%, 50% and 100% steps"

echo
echo "4) every pod runs the new image, and the stable ReplicaSet is the new one:"
pod_images() { k get pods -l app.kubernetes.io/name=orders --field-selector=status.phase=Running -o jsonpath='{range .items[*]}{.spec.containers[0].image}{"\n"}{end}'; }
only_new() { [[ "$(pod_images | grep -c .)" -eq 10 && "$(pod_images | sort -u)" == recadia-orders:canary-ok ]]; }
# pods of the old ReplicaSet being deleted still report Running: wait for them to be gone, then stay strict
wait_for 120 "10 running pods, all on the new image" only_new || true
images=$(pod_images)
echo "$images" | sort | uniq -c | sed 's/^/  /'
[[ "$(echo "$images" | grep -c .)" -eq 10 ]]
[[ "$(echo "$images" | sort -u)" == recadia-orders:canary-ok ]]

echo
echo "5) each gate was a canary vs stable analysis of traffic, error rate and latency, and passed:"
k get analysisrun -o json | python3 -I scripts/full/canary-record.py promoted "$new_hash" recadia-orders:canary-ok 2

echo
echo "6) nobody acted on the cluster: only Argo CD and the Rollouts controller wrote the Rollout:"
managers=$(k get rollout orders -o jsonpath='{.metadata.managedFields[*].manager}')
echo "  field managers of the Rollout: $managers"
! grep -q kubectl <<<"$managers" || { echo "  something other than Argo CD wrote the Rollout"; exit 1; }
