#!/usr/bin/env bash
# AC: the evening-smoke scenario played in the kind cluster delivers every order it places, with the same checks and thresholds as in the lite profile.
set -euo pipefail
export GOWORK=off
cluster="${ENV_CLUSTER:-recadia-env}"
ns=recadia
port="${ENV_SIM_PORT:-18083}"
work="$(mktemp -d)"
pf_pid=""
cleanup() {
  [[ -z "$pf_pid" ]] || kill "$pf_pid" 2>/dev/null || true
  rm -rf "$work"
  make --no-print-directory env-down >/dev/null 2>&1 || true
}
trap cleanup EXIT

json() { python3 -c 'import json,sys; d=json.load(sys.stdin)
for k in sys.argv[1].split("."): d=d[k]
print(d)' "$1"; }

echo "1) the cluster is up, with a fresh city (no order of an earlier run):"
make --no-print-directory env-up >/dev/null
echo "  ready"

echo
echo "2) evening-smoke is played by the city-sim in the cluster (about 3 minutes):"
kubectl --context "kind-$cluster" -n "$ns" port-forward svc/city-sim "$port:8080" >/dev/null 2>&1 &
pf_pid=$!
for _ in $(seq 1 30); do curl -sf "http://127.0.0.1:$port/readyz" >/dev/null && break; sleep 1; done
# scripts/sim.sh is the one `make sim` uses: it exits non-zero unless the scenario's own checks pass.
SIM_URL="http://127.0.0.1:$port" scripts/sim.sh evening-smoke | tee "$work/sim.txt"
summary=$(sed -n 's/^SUMMARY //p' "$work/sim.txt")
[[ -n "$summary" ]] || { echo "  the run printed no summary"; exit 1; }
placed=$(json orders.placed <<<"$summary")

echo
echo "3) every order went through its whole life, the thresholds of the lite evidence (m1-sim-end-to-end):"
for s in placed accepted offered picked_up delivered; do
  n=$(json "orders.$s" <<<"$summary")
  printf '  %-10s %s\n' "$s" "$n"
  [[ "$n" -ge 20 ]] || { echo "  only $n orders reached $s: too few for the scenario"; exit 1; }
  [[ "$n" -eq "$placed" ]] || { echo "  $n of $placed orders reached $s"; exit 1; }
done
[[ $(json failures <<<"$summary") -eq 0 ]] || { echo "  calls to the services failed"; exit 1; }

echo
echo "4) the orders service agrees, from its own database:"
run=$(json run <<<"$summary")
rows=$(kubectl --context "kind-$cluster" -n "$ns" exec deploy/mysql -- sh -c \
  "mysql -h127.0.0.1 -uroot -p\"\$MYSQL_ROOT_PASSWORD\" recadia -N -e \"SELECT state, COUNT(*) FROM orders WHERE idempotency_key LIKE '${run}-%' GROUP BY state\"")
echo "$rows" | sed 's/^/  /'
[[ "$(awk '$1 == "delivered" {print $2}' <<<"$rows")" == "$placed" ]] || { echo "  not every order is delivered in the orders database"; exit 1; }

echo
echo "5) the run played the plan its seed gives:"
go -C services/city-sim build -o "$work/city-sim" ./cmd/city-sim
planned=$("$work/city-sim" plan -scenario "$PWD/services/city-sim/scenarios/evening-smoke.json" | sed -n '1s/.*digest //p')
ran=$(json plan_digest <<<"$summary")
echo "  plan digest: planned $planned, played $ran"
[[ "$planned" == "$ran" ]] || exit 1
