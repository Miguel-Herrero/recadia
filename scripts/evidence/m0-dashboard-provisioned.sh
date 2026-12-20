#!/usr/bin/env bash
# AC: the RED dashboard is generated from code, provisioned into the lite
# Grafana, and its panels show the template's traffic: rate and duration per
# HTTP route and per consumer.
set -euo pipefail
make --no-print-directory up >/dev/null
set -a; source "${ENV_FILE:-.env.example}"; set +a
grafana="http://127.0.0.1:${GRAFANA_PORT:-3000}"
uid=recadia-service-red

echo "1) the committed JSON matches the code that generates it:"
(cd platform/observability && go test ./dashboards/ -run TestCommittedDashboardIsUpToDate -count=1) | sed 's/^/  /'

echo
echo "2) Grafana lists it:"
for _ in $(seq 1 30); do curl -sf "$grafana/api/dashboards/uid/$uid" -o /dev/null && break; sleep 1; done
curl -sf "$grafana/api/search?tag=recadia" | python3 -c '
import json,sys
for d in json.load(sys.stdin): print("  " + d["title"], "uid=" + d["uid"], "folder=" + d.get("folderTitle", "-"), "url=" + d["url"])'
curl -sf "$grafana/api/dashboards/uid/$uid" >"${TMPDIR:-/tmp}/dash.json"
python3 -c '
import json,sys
d=json.load(open(sys.argv[1]))
assert d["meta"]["provisioned"], "not provisioned from file"
print("  provisioned from file:", d["meta"]["provisionedExternalId"])' "${TMPDIR:-/tmp}/dash.json"

echo
echo "3) traffic: the template runs against the lite profile for 40 s"
source scripts/lib/template-service.sh
TEMPLATE_ENV=(OTEL_METRIC_EXPORT_INTERVAL=2000)
pid=""
work="$(mktemp -d)"
trap 'kill "$pid" 2>/dev/null || true; rm -rf "$work"' EXIT
start_template template_dashboard "$work"
for i in $(seq 1 40); do
  id=$(curl -sf -X POST http://127.0.0.1:18080/v1/items -H 'Content-Type: application/json' -d "{\"name\":\"item $i\"}" \
    | python3 -c 'import json,sys; print(json.load(sys.stdin)["id"])')
  curl -s -o /dev/null "http://127.0.0.1:18080/v1/items/$id"
  curl -s -o /dev/null http://127.0.0.1:18080/v1/items/missing-id
  sleep 1
done
echo "  sent 40 creates, 40 reads and 40 reads of a missing item"
echo "  events processed: $(grep -c '"item indexed"' "$work/log.json")"
kill -TERM "$pid"; wait "$pid" || true

prom="$grafana/api/datasources/proxy/uid/prometheus/api/v1/query"
for _ in $(seq 1 30); do
  n=$(curl -sf -G "$prom" --data-urlencode 'query=count(rate(messaging_process_duration_seconds_count{job="template"}[1m]) > 0)' \
    | python3 -c 'import json,sys; r=json.load(sys.stdin)["data"]["result"]; print(r[0]["value"][1] if r else 0)')
  [[ "$n" != 0 ]] && break
  sleep 2
done
echo "  metrics arrived in Prometheus"

echo
echo "4) every panel's query, as Grafana runs it for job=template:"
python3 - "$prom" "${TMPDIR:-/tmp}/dash.json" <<'PY'
import json, sys, urllib.parse, urllib.request
prom, path = sys.argv[1], sys.argv[2]
d = json.load(open(path))["dashboard"]
failed = False
row = ""
for p in d["panels"]:
    if p["type"] == "row":
        row = p["title"]
        print(f"  [{p['title']}]")
        continue
    for t in p["targets"]:
        expr = t["expr"].replace("$job", "template").replace("$__rate_interval", "1m")
        url = prom + "?" + urllib.parse.urlencode({"query": expr})
        result = json.load(urllib.request.urlopen(url))["data"]["result"]
        series = ", ".join(" ".join(v for k, v in sorted(r["metric"].items())) for r in result) or "no series"
        print(f"    {p['title']}: {len(result)} series ({series})")
        # With traffic every panel has data; ratios read 0 when nothing failed.
        # The template has no outbox; the Outbox row is proven against orders
        # by m1-orders-outbox-age-metric.
        if not result and row.startswith("Outbox"):
            print("      (no data expected: the template has no outbox; see m1-orders-outbox-age-metric)")
        elif not result:
            print("      ^ expected data: the template had traffic")
            failed = True
sys.exit(1 if failed else 0)
PY
