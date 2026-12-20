#!/usr/bin/env bash
# AC: the 30-second first-offer target is an SLO with burn-rate alerts, generated with Sloth, tested with promtool, and shown on a dashboard.
set -euo pipefail
source scripts/lib/lite-prometheus.sh
make --no-print-directory "$PWD/bin/sloth-v0.16.0" >/dev/null
make --no-print-directory "$PWD/bin/promtool-v3.17.0" >/dev/null
sloth="$PWD/bin/sloth-v0.16.0"
promtool="$PWD/bin/promtool-v3.17.0"
spec=platform/alerts/slo/dispatch.sloth.yml
rules=platform/alerts/rules/dispatch-slo.rules.yml
tests=platform/alerts/tests/dispatch-slo.test.yml
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

echo "1) the SLO is 99% of accepted orders with a first offer within 30 s, and the committed rules are what Sloth generates from it:"
grep -E '^\s+(- name|objective|description):' "$spec"
grep -qE '^    objective: 99$' "$spec"
grep -q 'result="late"' "$spec"
$sloth generate -i "$spec" -o "$work/generated.yml" 2>/dev/null
diff -u "$rules" "$work/generated.yml" && echo "  identical: $rules"
echo "  burn-rate alerts: $(grep -c '^  - alert: DispatchFirstOfferBudgetBurn' "$rules") (page and ticket)"
grep -A25 'alert: DispatchFirstOfferBudgetBurn' "$rules" | grep -q 'severity: page'
grep -A25 'alert: DispatchFirstOfferBudgetBurn' "$rules" | grep -q 'severity: ticket'

echo
echo "2) the alerts link to a runbook page that exists:"
url=$(grep -oE 'runbook_url: *[^ ]+' "$spec" | sed 's/runbook_url: *//')
slug=$(basename "$url")
[[ -f "docs/runbooks/$slug.md" ]]
grep -q "$slug.md" docs/runbooks/index.md
grep -q "runbooks/$slug.md" mkdocs.yml
echo "  $url -> docs/runbooks/$slug.md, in the index and the nav"

echo
echo "3) the promtool tests pass: a leak pages and tickets, no couriers pages, a healthy run is quiet, a budget-sized leak is quiet:"
$promtool test rules "$tests"

echo
echo "4) the tests fail when the SLI is wrong (errors counted as 'within' instead of 'late'):"
mkdir "$work/rules" "$work/tests"
sed 's/result=\\"late\\"/result=\\"within\\"/; s/result="late"/result="within"/' "$rules" >"$work/rules/dispatch-slo.rules.yml"
cmp -s "$rules" "$work/rules/dispatch-slo.rules.yml" && { echo "  the mutation changed nothing"; exit 1; }
cp "$tests" "$work/tests/dispatch-slo.test.yml"
if $promtool test rules "$work/tests/dispatch-slo.test.yml" >/dev/null 2>&1; then
  echo "  the tests still pass with a wrong SLI: they prove nothing"; exit 1
fi
echo "  the tests fail, as they should"

echo
echo "5) the SLO is on a dashboard, generated from code: the committed JSON matches, and it reads the SLO's recording rules:"
(cd platform/observability && GOWORK=off go test ./dashboards/ -run 'Dispatch' -count=1 -v) | grep -E '^(--- |ok|FAIL)' | sed 's/^/  /'
grep -q 'slo:period_error_budget_remaining:ratio' platform/observability/grafana/dashboards/recadia-dispatch.json
grep -q 'first-offer-within-30s' platform/observability/grafana/dashboards/recadia-dispatch.json
echo "  platform/observability/grafana/dashboards/recadia-dispatch.json shows the error budget and the burn of first-offer-within-30s"

echo
echo "6) the lite Grafana lists it and the lite Prometheus loaded the rules:"
make --no-print-directory up >/dev/null
set -a; source "${ENV_FILE:-.env.example}"; set +a
grafana="http://127.0.0.1:${GRAFANA_PORT:-3000}"
for _ in $(seq 1 30); do curl -sf "$grafana/api/dashboards/uid/recadia-dispatch" -o /dev/null && break; sleep 1; done
curl -sf "$grafana/api/dashboards/uid/recadia-dispatch" | python3 -c '
import json, sys
d = json.load(sys.stdin)
assert d["meta"]["provisioned"], "not provisioned from file"
print("  Grafana: " + d["dashboard"]["title"] + ", provisioned from file, panels: " + ", ".join(p["title"] for p in d["dashboard"]["panels"] if p["type"] != "row"))'
for _ in $(seq 1 30); do
  loaded=$(prom_get /api/v1/rules | python3 -c '
import json, sys
names = {r.get("name") for g in json.load(sys.stdin)["data"]["groups"] for r in g["rules"]}
print(" ".join(sorted(n for n in names if n and n.startswith("Dispatch"))))')
  [[ "$loaded" == *DispatchFirstOfferBudgetBurn* && "$loaded" == *DispatchUnassignedOrderTooOld* ]] && break
  sleep 2
done
echo "  Prometheus loaded: $loaded"
[[ "$loaded" == *DispatchFirstOfferBudgetBurn* ]]

echo
echo "7) the repository's alert check passes:"
make --no-print-directory alerts-check
