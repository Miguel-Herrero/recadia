#!/usr/bin/env bash
# AC: the orders service exposes the age of the oldest unpublished outbox entry, 0 when there is none: with the publisher stopped the age grows, once it restarts it returns to 0, and the dashboard panel's query returns data.
set -euo pipefail
source scripts/lib/orders-service.sh
pid=""
work="$(mktemp -d)"
trap 'kill "$pid" 2>/dev/null || true; rm -rf "$work"' EXIT
orders_setup orders_evidence_outbox_age "$work"
grafana="http://127.0.0.1:${GRAFANA_PORT:-3000}"
prom="$grafana/api/datasources/proxy/uid/prometheus/api/v1/query"

# age <promql>: the first value of the result, or "none".
query() {
  curl -sf -G "$prom" --data-urlencode "query=$1" | python3 -c '
import json, sys
r = json.load(sys.stdin)["data"]["result"]
print(r[0]["value"][1] if r else "none")'
}
age() { query 'max by (job) (orders_outbox_oldest_pending_age_seconds{job="orders"})'; }
# Whole seconds, so the shell can compare them; "none" stays "none".
secs() { python3 -c 'import sys; v=sys.argv[1]; print(v if v == "none" else int(float(v)))' "$1"; }

# Metrics are exported every 2 s instead of every 15 s.
echo "1) the relay sleeps for a minute, so nothing is published; an order is placed:"
orders_start OTEL_METRIC_EXPORT_INTERVAL=2000 RELAY_INTERVAL=60s
r=$(place age-metric-1); echo "  placed: $(status_of "$r")"
[[ "$(status_of "$r")" == 201 ]]
[[ "$(mysql_query "SELECT COUNT(*) FROM outbox WHERE published_at IS NULL")" == 1 ]]

echo
echo "2) the age is reported and grows while the publisher is stopped:"
first=none
for _ in $(seq 1 30); do first=$(secs "$(age)"); [[ "$first" != none ]] && break; sleep 1; done
echo "  first reading: ${first}s"
[[ "$first" != none ]] || { echo "  the metric never arrived in Prometheus"; exit 1; }
sleep 12
second=$(secs "$(age)")
echo "  12 s later: ${second}s"
[[ "$second" != none ]] && (( second >= first + 8 )) || { echo "  the age did not grow"; exit 1; }

echo
echo "3) the publisher restarts and announces the order; the age returns to 0:"
orders_kill
orders_start OTEL_METRIC_EXPORT_INTERVAL=2000 RELAY_INTERVAL=200ms
for _ in $(seq 1 30); do
  [[ "$(mysql_query "SELECT COUNT(*) FROM outbox WHERE published_at IS NULL")" == 0 ]] && break
  sleep 1
done
back=none
for _ in $(seq 1 30); do back=$(secs "$(age)"); [[ "$back" == 0 ]] && break; sleep 1; done
echo "  reading after restart: ${back}s"
[[ "$back" == 0 ]]

echo
echo "4) the dashboard panel next to the RED panels returns data for job=orders:"
python3 - "$prom" platform/observability/grafana/dashboards/recadia-service-red.json <<'PY'
import json, sys, urllib.parse, urllib.request
prom, path = sys.argv[1], sys.argv[2]
panels = json.load(open(path))["panels"]
titles = [p["title"] for p in panels]
print("  panels in order:", ", ".join(titles))
i = titles.index("Oldest unpublished outbox entry")
assert "Processing p99" in titles[:i], "the panel must sit with the RED panels"
expr = panels[i]["targets"][0]["expr"].replace("$job", "orders").replace("$__rate_interval", "1m")
url = prom + "?" + urllib.parse.urlencode({"query": expr})
result = json.load(urllib.request.urlopen(url))["data"]["result"]
print(f"  {expr}\n  -> {len(result)} series, value {result[0]['value'][1] if result else 'none'}")
sys.exit(0 if result else 1)
PY
