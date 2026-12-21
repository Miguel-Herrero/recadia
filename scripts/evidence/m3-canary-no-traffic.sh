#!/usr/bin/env bash
# AC: a new image of orders released while nothing sends it requests (no load, no city-sim) is not promoted: the analysis fails on canary-has-traffic and the Rollout does not reach the next step.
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
  rm -rf "$work"
  [[ "${FULL_KEEP:-}" == 1 ]] || make --no-print-directory down PROFILE=full >/dev/null 2>&1 || true
}
trap cleanup EXIT

echo "1) the full profile is up, and nothing is sending orders requests:"
make --no-print-directory up PROFILE=full >/dev/null
settled() { [[ "$(rollout_field '{.status.phase}')" == Healthy ]]; }
wait_for 300 "the Rollout of orders is Healthy" settled
before=$(rollout_field '{.status.currentPodHash}')
stable_image=$(k get deployment orders -o jsonpath='{.spec.template.spec.containers[0].image}')
echo "  stable version: $stable_image (pod template $before)"
# No load pod and no scenario of city-sim is started by this script. The health checks do not count:
# the service leaves /healthz and /readyz out of its HTTP metrics.
[[ -z "$(k get pod canary-load -o name --ignore-not-found)" ]] || { echo "  a load pod is running"; exit 1; }

echo
echo "2) a healthy new image is committed to gitops/, and still nothing calls it:"
docker tag recadia-orders:full recadia-orders:canary-idle
make --no-print-directory full-load IMAGE=recadia-orders:canary-idle >/dev/null
release_orders canary-idle

echo
echo "3) the new version must not get past the first step:"
max=0
max_step=0
last=""
new_hash=""
deadline=$((SECONDS + 600))
while :; do
  hash=$(rollout_field '{.status.currentPodHash}')
  phase=$(rollout_field '{.status.phase}')
  step=$(rollout_field '{.status.currentStepIndex}')
  if [[ -n "$hash" && "$hash" != "$before" ]]; then
    new_hash=$hash
    n=$(new_rs_replicas "$hash")
    (( n <= max )) || max=$n
    (( ${step:-0} <= max_step )) || max_step=${step:-0}
    now="new version: $n pods, step ${step:-?}, $phase"
    [[ "$now" == "$last" ]] || { echo "  $now"; last="$now"; }
    [[ "$phase" != Degraded ]] || break
    [[ "$phase" != Healthy ]] || { echo "  a version nobody called was promoted"; exit 1; }
  fi
  (( SECONDS < deadline )) || { echo "  timed out: the uncalled version was not stopped"; exit 1; }
  sleep 2
done
echo "  at most $max pod(s) of 10 ran the new version; the Rollout never went past step index $max_step"
# Step index 0 is 10%, 1 is its analysis, 2 is 50%: a promotion would show index 2 or more.
[[ "$max" -le 1 ]] || { echo "  the new version went past the first step (10%)"; exit 1; }
[[ "$max_step" -le 1 ]] || { echo "  the Rollout reached the next step"; exit 1; }
[[ "$(rollout_field '{.status.abort}')" == true ]]
[[ "$(rollout_field '{.status.stableRS}')" == "$before" ]] || { echo "  the stable version is not the one that was running"; exit 1; }

echo
echo "4) Prometheus has no request of the new version, so the measurement had nothing to pass on:"
result=$(prom_query "sum(rate(http_server_request_duration_seconds_count{k8s_pod_name=~\"orders-${new_hash}-.+\"}[5m]))")
echo "  requests per second of orders-$new_hash: $result"
[[ "$result" == "[]" ]] || { echo "  the new version was called: this is not a no-traffic test"; exit 1; }

echo
echo "5) the record: the analysis failed on traffic and never passed it:"
echo "  rollout message: $(rollout_field '{.status.message}')"
k get analysisrun -o json | python3 -I scripts/full/canary-record.py no-traffic "$new_hash" recadia-orders:canary-idle 1
