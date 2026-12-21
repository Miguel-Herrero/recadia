#!/usr/bin/env bash
# AC: the dinner-peak scenario at 1/20 scale re-checks the dispatch target: at least 99% of accepted orders get their first offer within 30 s of the shop's accept, measured on the bus.
set -euo pipefail
export GOWORK=off
source scripts/lib/lite-prometheus.sh
set -a; source "${ENV_FILE:-.env.example}"; set +a
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

json() { python3 -c 'import json,sys; d=json.load(sys.stdin)
for k in sys.argv[1].split("."): d=d[k]
print(d)' "$1"; }

echo "1) what the scenario asks: one city at 1/20 scale, enough orders to tell 99% apart:"
python3 - services/city-sim/scenarios/dinner-peak.json <<'EOF'
import json, sys
s = json.load(open(sys.argv[1])); c = s["checks"]
assert s["scale"] == 0.05
assert c["first_offer_share"] == 0.99 and c["first_offer_within"] == "30s"
# one late order out of N is 100/N percent: with fewer than 100 orders it already breaks 99%
assert c["min_orders"] >= 100, "the scenario would accept a run too small to judge 99%"
print(f"  {s['city']}, scale {s['scale']}, {c['first_offer_share']:.0%} within {c['first_offer_within']}, at least {c['min_orders']} orders")
EOF

echo
echo "1b) no order of an earlier run is still being dispatched:"
require_quiet_dispatch
echo "  none"

echo
echo "2) the dinner peak played in the lite profile (about 12 minutes); the simulator times the shop's accept to the first offer on the bus:"
make --no-print-directory sim SCENARIO=dinner-peak | tee "$work/sim.txt"
summary=$(sed -n 's/^SUMMARY //p' "$work/sim.txt")
[[ -n "$summary" ]] || { echo "  the run printed no summary"; exit 1; }
run=$(json run <<<"$summary")

echo
echo "3) the verdict, from the counts, not from the simulator's word:"
accepted=$(json orders.accepted <<<"$summary")
within=$(json first_offer.within <<<"$summary")
late=$(json first_offer.late <<<"$summary")
never=$(json first_offer.never <<<"$summary")
echo "  $accepted accepted orders: $within within 30 s, $late later, $never never offered"
[[ "$accepted" -ge 100 ]] || { echo "  only $accepted orders: too few to tell 99% apart"; exit 1; }
[[ $((within + late + never)) -eq "$accepted" ]] || { echo "  the counts do not add up to the accepted orders"; exit 1; }
python3 - "$within" "$accepted" <<'EOF'
import sys
within, accepted = int(sys.argv[1]), int(sys.argv[2])
share = within / accepted
print(f"  {share:.2%} within 30 s (want at least 99%)")
sys.exit(0 if share >= 0.99 else 1)
EOF

echo
echo "4) the same counts are in the lite Prometheus for this run:"
prom_first() {
  lite_compose exec -T lgtm curl -sfG --data-urlencode "query=sum by (result) (city_sim_first_offer_total{run=\"$run\"})" http://127.0.0.1:9090/api/v1/query |
    python3 -c 'import json,sys
for r in json.load(sys.stdin)["data"]["result"]: print(r["metric"]["result"], int(float(r["value"][1])))'
}
for _ in $(seq 1 24); do
  got=$(prom_first | awk '$1 == "within" {print $2}')
  [[ "${got:-0}" -eq "$within" ]] && break
  sleep 5
done
echo "  city_sim_first_offer_total{result=\"within\"} = ${got:-0}"
[[ "${got:-0}" -eq "$within" ]] || { echo "  the metric says ${got:-0}, the run said $within"; exit 1; }
