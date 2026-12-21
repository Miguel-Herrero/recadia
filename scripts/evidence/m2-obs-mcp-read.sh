#!/usr/bin/env bash
# AC: through the observability MCP server, a PromQL, a LogQL and a TraceQL query against the running lite stack return data from Recadia's services, and the docs say how a runner connects and which server and version were chosen.
set -euo pipefail
source scripts/lib/lite-prometheus.sh
source scripts/lib/orders-service.sh
set -a; source "${ENV_FILE:-.env.example}"; set +a
mcp="http://127.0.0.1:${OBS_MCP_PORT:-8100}/mcp"
client=scripts/lib/mcp_client.py
orders="http://127.0.0.1:${ORDERS_HTTP_PORT:-8080}"

# retry <what> <command...>: the command runs up to 40 times, 3 s apart, until it succeeds.
retry() {
  local what="$1"; shift
  for _ in $(seq 1 40); do "$@" >/dev/null 2>&1 && return 0; sleep 3; done
  echo "  $what: no data after 2 minutes; last answer:"; "$@" 2>&1 | head -c 600 || true
  return 1
}
mcp_call() { "$client" "$mcp" call "$1" "$2"; }

echo "1) make up starts the observability MCP server, and it answers on the loopback only:"
make --no-print-directory up >/dev/null
lite_compose ps --format '{{.Service}} {{.Health}}' | grep -x 'obs-mcp healthy'
lite_compose port obs-mcp 8000 | grep -x "127.0.0.1:${OBS_MCP_PORT:-8100}"
echo "  obs-mcp is healthy on 127.0.0.1:${OBS_MCP_PORT:-8100}"

echo
echo "2) it offers the tools an engineer uses to look:"
tools=$("$client" "$mcp" tools)
for t in query_prometheus query_loki_logs tempo_traceql-search search_dashboards alerting_manage_rules; do
  grep -qx "$t" <<<"$tools" || { echo "  tool $t is not offered"; exit 1; }
done
echo "  query_prometheus query_loki_logs tempo_traceql-search search_dashboards alerting_manage_rules"

echo
echo "3) traffic: an order is placed, so there is something to see:"
key="obs-mcp-$(date +%s)-$RANDOM"
r=$(curl -s -w ' %{http_code}' -X POST "$orders/v1/orders" -H "Idempotency-Key: $key" -H 'Content-Type: application/json' -d "$ORDERS_BODY")
[[ "${r##* }" == 201 ]] || { echo "  POST /v1/orders -> $r"; exit 1; }
echo "  201 Created"

echo
echo "4) PromQL: the metrics of orders:"
promql_args='{"datasourceUid":"prometheus","expr":"target_info{job=\"orders\"}","queryType":"instant","endTime":"now"}'
promql() { mcp_call query_prometheus "$promql_args" | grep -q orders; }
retry "PromQL" promql
mcp_call query_prometheus "$promql_args" | head -c 400; echo

echo
echo "5) LogQL: the logs of orders:"
logql() { mcp_call query_loki_logs '{"datasourceUid":"loki","logql":"{service_name=\"orders\"}","limit":3}' | grep -q '"line"'; }
retry "LogQL" logql
mcp_call query_loki_logs '{"datasourceUid":"loki","logql":"{service_name=\"orders\"}","limit":3}' | head -c 500; echo

echo
echo "6) TraceQL: the traces of orders:"
traceql() { mcp_call tempo_traceql-search '{"datasourceUid":"tempo","query":"{ resource.service.name = \"orders\" }"}' | grep -q traceID; }
retry "TraceQL" traceql
mcp_call tempo_traceql-search '{"datasourceUid":"tempo","query":"{ resource.service.name = \"orders\" }"}' | head -c 500; echo

echo
echo "7) dashboards and alert rules can be listed:"
mcp_call search_dashboards '{"query":"Service RED"}' | grep -q 'Service RED'
echo "  dashboard Service RED found"
mcp_call alerting_manage_rules '{"operation":"list","datasource_uid":"prometheus"}' | grep -q ServiceDown
echo "  alert rule ServiceDown found"

echo
echo "8) the docs say how a runner connects, and the ADR records the server and its version:"
image=$(sed -n 's/^    image: \(grafana\/mcp-grafana:[0-9.]*\)$/\1/p' platform/lite/compose.yaml)
[[ -n "$image" ]] || { echo "  no pinned grafana/mcp-grafana image in platform/lite/compose.yaml"; exit 1; }
adr=$(ls docs/adr/*-observability-mcp*.md)
grep -q "$image" "$adr" || { echo "  $adr does not name $image"; exit 1; }
grep -q "$(basename "$adr")" docs/adr/README.md || { echo "  the ADR is not in docs/adr/README.md"; exit 1; }
grep -q "http://127.0.0.1:8100/mcp" docs/playbook/agents.md || { echo "  docs/playbook/agents.md does not give the server's address"; exit 1; }
echo "  $(basename "$adr") records $image; docs/playbook/agents.md gives the address"
