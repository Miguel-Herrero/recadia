#!/usr/bin/env bash
# AC: a new image of orders with an injected fault that fails part of its requests is stopped at the first step and rolled back automatically, while city-sim keeps placing orders, the orders placed meanwhile are delivered within the scenario's thresholds, and the rollback leaves a record of which version, at which step and which measurement failed.
set -euo pipefail
export GOWORK=off
cluster="${FULL_CLUSTER:-recadia-full}"
ctx="k3d-$cluster"
ns=recadia
port="${FULL_SIM_PORT:-18084}"
work="$(mktemp -d)"
pf_pid=""
sim_pid=""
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
  [[ -z "$sim_pid" ]] || kill "$sim_pid" 2>/dev/null || true
  [[ -z "$pf_pid" ]] || kill "$pf_pid" 2>/dev/null || true
  rm -rf "$work"
  [[ "${FULL_KEEP:-}" == 1 ]] || make --no-print-directory down PROFILE=full >/dev/null 2>&1 || true
}
trap cleanup EXIT

json() { python3 -I -c 'import json,sys; d=json.load(sys.stdin)
for k in sys.argv[1].split("."): d=d[k]
print(d)' "$1"; }

echo "1) a test image with the fault is built; the repository cannot turn the fault on:"
make --no-print-directory full-check >/dev/null
docker build --quiet --build-arg GO_TAGS=faultinject --build-arg VERSION=fault -t recadia-orders:fault services/orders >/dev/null
echo "  recadia-orders:fault built with -tags faultinject; full-check found no reference to it in gitops/ or platform/"

echo
echo "2) the full profile is up, and orders runs as a Rollout of 10 pods:"
make --no-print-directory up PROFILE=full >/dev/null
settled() { [[ "$(rollout_field '{.status.phase}')" == Healthy ]]; }
wait_for 300 "the Rollout of orders is Healthy" settled
before=$(rollout_field '{.status.currentPodHash}')
stable_image=$(k get deployment orders -o jsonpath='{.spec.template.spec.containers[0].image}')
echo "  stable version: $stable_image (pod template $before)"
make --no-print-directory full-load IMAGE=recadia-orders:fault >/dev/null
start_load

echo
echo "3) city-sim plays evening-smoke, and the faulty image is committed to gitops/ while it plays:"
kubectl --context "$ctx" -n "$ns" port-forward svc/city-sim "$port:8080" >/dev/null 2>&1 &
pf_pid=$!
for _ in $(seq 1 30); do curl -sf "http://127.0.0.1:$port/readyz" >/dev/null && break; sleep 1; done
SIM_URL="http://127.0.0.1:$port" scripts/sim.sh evening-smoke >"$work/sim.txt" 2>&1 &
sim_pid=$!
sleep 10
release_orders fault

echo
echo "4) the new version is stopped at the first step and the Rollout goes back to the stable one:"
max=0
last=""
deadline=$((SECONDS + 600))
while :; do
  hash=$(rollout_field '{.status.currentPodHash}')
  phase=$(rollout_field '{.status.phase}')
  step=$(rollout_field '{.status.currentStepIndex}')
  if [[ -n "$hash" && "$hash" != "$before" ]]; then
    n=$(new_rs_replicas "$hash")
    (( n <= max )) || max=$n
    now="new version: $n pods, step ${step:-?}, $phase"
    [[ "$now" == "$last" ]] || { echo "  $now"; last="$now"; }
    new_hash=$hash
    [[ "$phase" != Degraded ]] || break
    [[ "$phase" != Healthy ]] || { echo "  the faulty version was promoted"; exit 1; }
  fi
  (( SECONDS < deadline )) || { echo "  timed out: the faulty version was not stopped"; exit 1; }
  sleep 2
done
echo "  at most $max pod(s) of 10 ever ran the new version"
[[ "$max" -le 1 ]] || { echo "  the new version went past the first step (10%)"; exit 1; }
[[ "$(rollout_field '{.status.abort}')" == true ]]
[[ "$(rollout_field '{.status.stableRS}')" == "$before" ]] || { echo "  the stable version is not the one that was running"; exit 1; }
gone() { [[ "$(new_rs_replicas "$new_hash")" == 0 ]]; }
wait_for 120 "no pod runs the new version any more" gone
pod_images() { k get pods -l app.kubernetes.io/name=orders --field-selector=status.phase=Running -o jsonpath='{range .items[*]}{.spec.containers[0].image}{"\n"}{end}' | sort -u; }
only_stable() { [[ "$(pod_images)" == "$stable_image" ]]; }
# pods being deleted still report Running: wait for them to be gone, then stay strict
wait_for 120 "every running pod has the stable image" only_stable || true
images=$(pod_images)
[[ "$images" == "$stable_image" ]] || { echo "  pods still run another image:"; echo "$images"; exit 1; }
echo "  every orders pod runs $stable_image"

echo
echo "5) the record of the rollback: which version, which step, which measurement:"
echo "  rollout message: $(rollout_field '{.status.message}')"
k get analysisrun -o json | python3 -I scripts/full/canary-record.py stopped "$new_hash" recadia-orders:fault 1

echo
echo "6) city-sim kept placing orders, and what was placed meanwhile is delivered within the thresholds:"
wait "$sim_pid" || true
sim_pid=""
cat "$work/sim.txt"
summary=$(sed -n 's/^SUMMARY //p' "$work/sim.txt")
[[ -n "$summary" ]] || { echo "  the run printed no summary"; exit 1; }
placed=$(json orders.placed <<<"$summary")
for s in placed accepted offered picked_up delivered; do
  n=$(json "orders.$s" <<<"$summary")
  printf '  %-10s %s\n' "$s" "$n"
  [[ "$n" -ge 20 ]] || { echo "  only $n orders reached $s: too few for the scenario"; exit 1; }
  [[ "$n" -eq "$placed" ]] || { echo "  $n of $placed orders reached $s"; exit 1; }
done
[[ $(json failures <<<"$summary") -eq 0 ]] || { echo "  calls to the services failed"; exit 1; }
grep -qx PASS "$work/sim.txt" || { echo "  the scenario's own checks did not pass"; exit 1; }
run=$(json run <<<"$summary")
rows=$(k exec deploy/mysql -- sh -c \
  "mysql -h127.0.0.1 -uroot -p\"\$MYSQL_ROOT_PASSWORD\" recadia -N -e \"SELECT state, COUNT(*) FROM orders WHERE idempotency_key LIKE '${run}-%' GROUP BY state\"")
echo "$rows" | sed 's/^/  /'
[[ "$(awk '$1 == "delivered" {print $2}' <<<"$rows")" == "$placed" ]] || { echo "  not every order is delivered in the orders database"; exit 1; }
