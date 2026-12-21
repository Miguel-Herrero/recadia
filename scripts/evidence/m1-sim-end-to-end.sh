#!/usr/bin/env bash
# AC: make sim SCENARIO=<name> plays a scenario against the lite profile, takes orders through placed, accepted, offered, picked up and delivered, and the counts show up in metrics.
set -euo pipefail
export GOWORK=off
source scripts/lib/lite-prometheus.sh
set -a; source "${ENV_FILE:-.env.example}"; set +a
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

json() { python3 -c 'import json,sys; d=json.load(sys.stdin)
for k in sys.argv[1].split("."): d=d[k]
print(d)' "$1"; }

echo "0) no order of an earlier run is still being dispatched:"
require_quiet_dispatch
echo "  none"

echo
echo "1) make sim SCENARIO=evening-smoke plays the scenario in the lite profile (about 3 minutes):"
make --no-print-directory sim SCENARIO=evening-smoke | tee "$work/sim.txt"
summary=$(sed -n 's/^SUMMARY //p' "$work/sim.txt")
[[ -n "$summary" ]] || { echo "  the run printed no summary"; exit 1; }
run=$(json run <<<"$summary")
placed=$(json orders.placed <<<"$summary")
echo "  run $run placed $placed orders"

echo
echo "2) every order went through its whole life, by the simulator's own count:"
stages=(placed accepted offered picked_up delivered)
for s in "${stages[@]}"; do
  n=$(json "orders.$s" <<<"$summary")
  printf '  %-10s %s\n' "$s" "$n"
  [[ "$n" -ge 20 ]] || { echo "  only $n orders reached $s: too few for the scenario"; exit 1; }
  [[ "$n" -eq "$placed" ]] || { echo "  $n of $placed orders reached $s"; exit 1; }
done
[[ $(json failures <<<"$summary") -eq 0 ]] || { echo "  calls to the services failed"; exit 1; }

echo
echo "3) the orders service agrees, from its own database (the simulator's keys start with the run id):"
rows=$(lite_compose exec -T mysql mysql -uroot -p"$MYSQL_ROOT_PASSWORD" recadia -N \
  -e "SELECT state, COUNT(*) FROM orders WHERE idempotency_key LIKE '${run}-%' GROUP BY state" 2>/dev/null)
echo "$rows" | sed 's/^/  /'
[[ "$(awk '$1 == "delivered" {print $2}' <<<"$rows")" == "$placed" ]] || { echo "  not every order is delivered in the orders database"; exit 1; }

echo
echo "4) the same counts are in the lite Prometheus, by stage and for this run:"
prom_stage() { # prints "<stage> <count>" for the run
  lite_compose exec -T lgtm curl -sfG --data-urlencode "query=sum by (stage) (city_sim_orders_total{run=\"$run\"})" http://127.0.0.1:9090/api/v1/query |
    python3 -c 'import json,sys
for r in json.load(sys.stdin)["data"]["result"]: print(r["metric"]["stage"], int(float(r["value"][1])))'
}
for _ in $(seq 1 24); do
  got=$(prom_stage | sort)
  want=$(for s in "${stages[@]}"; do echo "$s $placed"; done | sort)
  [[ "$got" == "$want" ]] && break
  sleep 5
done
echo "$got" | sed 's/^/  city_sim_orders_total{stage=...} /'
[[ "$got" == "$want" ]] || { echo "  Prometheus does not hold $placed orders at every stage"; exit 1; }
first=$(lite_compose exec -T lgtm curl -sfG --data-urlencode "query=sum(city_sim_first_offer_total{run=\"$run\"})" http://127.0.0.1:9090/api/v1/query |
  python3 -c 'import json,sys; print(int(float(json.load(sys.stdin)["data"]["result"][0]["value"][1])))')
echo "  city_sim_first_offer_total (within + late + never): $first"
[[ "$first" -eq "$placed" ]] || { echo "  $first first offers counted for $placed accepted orders"; exit 1; }

echo
echo "5) the run played the plan its seed gives:"
go -C services/city-sim build -o "$work/city-sim" ./cmd/city-sim
planned=$("$work/city-sim" plan -scenario "$PWD/services/city-sim/scenarios/evening-smoke.json" | sed -n '1s/.*digest //p')
ran=$(json plan_digest <<<"$summary")
echo "  plan digest: planned $planned, played $ran"
[[ "$planned" == "$ran" ]] || exit 1

echo
echo "6) the service stays up and keeps reporting, so ServiceDown stays quiet:"
[[ $(prom_query 'target_info{job="city-sim"}') -ge 1 ]] || { echo "  no target_info for city-sim"; exit 1; }
echo "  target_info{job=\"city-sim\"} present"
