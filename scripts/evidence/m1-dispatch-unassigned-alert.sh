#!/usr/bin/env bash
# AC: the age of the oldest order still waiting for a courier is a metric per city; an alert fires when it stays over 10 minutes for 2 minutes, and links to a runbook.
set -euo pipefail
source scripts/lib/dispatch-service.sh
source scripts/lib/lite-prometheus.sh
rules=platform/alerts/rules/dispatch.rules.yml
tests=platform/alerts/tests/dispatch.test.yml
make --no-print-directory "$PWD/bin/promtool-v3.17.0" >/dev/null
promtool="$PWD/bin/promtool-v3.17.0"
work="$(mktemp -d)"
trap 'dsp_stop_all; rm -rf "$work"' EXIT

echo "1) the rule is valid and has the threshold and duration of the criterion (over 10 minutes = 600 s, for 2m):"
$promtool check rules "$rules"
grep -qE '^          max by \(city\) \(dispatch_unassigned_order_oldest_age_seconds\{job="dispatch"\}\) > 600$' "$rules"
grep -A8 'alert: DispatchUnassignedOrderTooOld' "$rules" | grep -qE '^        for: 2m$'
echo "  per city, over 600 s, for 2m"

echo
echo "2) it links to a runbook that exists in docs/runbooks:"
url=$(grep -A8 'alert: DispatchUnassignedOrderTooOld' "$rules" | grep -oE 'runbook_url: *[^ ]+' | sed 's/runbook_url: *//')
echo "  $url"
slug=$(basename "$url")
[[ -f "docs/runbooks/$slug.md" ]] || { echo "  no docs/runbooks/$slug.md"; exit 1; }
grep -q "DispatchUnassignedOrderTooOld" "docs/runbooks/$slug.md"
grep -q "$slug.md" docs/runbooks/index.md
grep -q "runbooks/$slug.md" mkdocs.yml
echo "  docs/runbooks/$slug.md exists, names the alert, and is in the index and the nav"

echo
echo "3) the promtool tests pass, and they cover firing, not firing and resolving:"
$promtool test rules "$tests"
grep -q 'alertname: DispatchUnassignedOrderTooOld' "$tests"
fired=$(grep -c 'city: madrid, severity: page' "$tests")
quiet=$(awk '/alertname: DispatchUnassignedOrderTooOld/{a=1; next} a && /exp_alerts: \[\]/{n++} {a=0} END{print n}' "$tests")
echo "  expectations that fire: $fired; that stay quiet: $quiet"
(( fired >= 1 && quiet >= 1 ))

echo
echo "4) the tests fail when the rule is wrong (threshold raised to 3000 s):"
mkdir "$work/rules" "$work/tests"
sed 's/> 600$/> 3000/' "$rules" >"$work/rules/dispatch.rules.yml"
cp "$tests" "$work/tests/dispatch.test.yml"
if $promtool test rules "$work/tests/dispatch.test.yml" >/dev/null 2>&1; then
  echo "  the tests still pass with a wrong threshold: they prove nothing"; exit 1
fi
echo "  the tests fail, as they should"

echo
echo "5) a run with no couriers: dispatch reports the age of the waiting orders, per city, to Prometheus."
city="evidence-$RANDOM"
dsp_setup "$work"
dsp_start_all
dsp_sim -scenario nocouriers -city "$city" -duration 40s
sleep 5  # the next export to Prometheus
query() { # <promql> -> first value, or empty
  lite_compose exec -T lgtm curl -sfG --data-urlencode "query=$1" http://127.0.0.1:9090/api/v1/query |
    python3 -c 'import json,sys; r=json.load(sys.stdin)["data"]["result"]; print(r[0]["value"][1] if r else "")'
}
sel="dispatch_unassigned_order_oldest_age_seconds{job=\"dispatch\",city=\"$city\"}"
a=$(query "$sel")
sleep 10
b=$(query "$sel")
echo "  $sel = $a, ten seconds later $b"
python3 -c 'import sys; a, b = float(sys.argv[1]), float(sys.argv[2]); assert a >= 40, "the oldest order has waited at least 40 s"; assert b > a + 5, "and it keeps growing"' "$a" "$b"
echo "  the metric has the city label and grows while no courier takes the order"
over=$(query "max by (city) ($sel) > 30")
[[ -n "$over" ]] || { echo "  the alert expression (with a 30 s threshold for this short run) selects nothing"; exit 1; }
echo "  the alert's expression, with the threshold lowered to 30 s for a 40 s run, selects this city: $over"
echo "  (the 10-minute threshold and the 2-minute wait are what step 3 proves, in simulated time)"

echo
echo "6) the repository's alert check passes (alertlint: runbook page exists, no or vector(0)):"
make --no-print-directory alerts-check
