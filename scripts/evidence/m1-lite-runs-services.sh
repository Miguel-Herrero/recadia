#!/usr/bin/env bash
# AC: make up builds and starts orders, migrated and wired to the database, the bus and telemetry, answers on its health endpoint, and adding the next service is one entry.
set -euo pipefail
source scripts/lib/lite-prometheus.sh
source scripts/lib/orders-service.sh
set -a; source "${ENV_FILE:-.env.example}"; set +a
url="http://127.0.0.1:${ORDERS_HTTP_PORT:-8080}"

echo "1) make up builds and starts orders:"
make --no-print-directory up
lite_compose ps --format '{{.Service}} {{.Health}}' | grep -x 'orders healthy'
echo "  orders is healthy"

echo
echo "2) it answers on its health endpoint:"
curl -sf "$url/readyz" && echo "  GET /readyz -> 200"

echo
echo "3) migrated: the orders table exists in the lite database:"
ORDERS_DB=recadia
mysql_query "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema='recadia' AND table_name='orders'" | grep -qx 1
echo "  recadia.orders exists"

echo
echo "4) wired to the database and the bus: an order is stored and its event reaches JetStream:"
before=$(stream_messages)
key="lite-$(date +%s)-$RANDOM"
r=$(curl -s -w ' %{http_code}' -X POST "$url/v1/orders" -H "Idempotency-Key: $key" -H 'Content-Type: application/json' -d "$ORDERS_BODY")
[[ "${r##* }" == 201 ]] || { echo "  POST /v1/orders -> $r"; exit 1; }
for _ in $(seq 1 20); do
  after=$(stream_messages); [[ "$after" -gt "$before" ]] && break; sleep 1
done
[[ "$after" -gt "$before" ]] || { echo "  no event reached the ORDERS stream"; exit 1; }
echo "  201 Created; ORDERS stream $before -> $after messages"

echo
echo "5) wired to telemetry: the lite Prometheus has the metrics of orders:"
for _ in $(seq 1 24); do
  [[ $(prom_query 'target_info{job="orders"}') -ge 1 ]] && ok=1 && break; ok=0; sleep 5
done
[[ $ok -eq 1 ]] || { echo "  no target_info for job orders"; exit 1; }
echo "  target_info{job=\"orders\"} present"

echo
echo "6) the next service is one entry: services are listed only in compose.yaml, migrations are found by directory:"
lite_compose config --services | grep -qx orders
grep -q 'services/\*/migrations' platform/lite/migrate.sh
if grep -n 'orders' platform/lite/lite.mk platform/lite/migrate.sh platform/lite/init.sh platform/lite/rules-check.sh; then
  echo "  a lite script names a service: adding one would need more than an entry"; exit 1
fi
echo "  lite.mk and the scripts name no service"
