#!/usr/bin/env bash
# AC: the template runs against the lite profile: readiness, an API round trip,
# the event through the outbox and the task worker, logs with trace_id, and a
# graceful shutdown on SIGTERM.
set -euo pipefail
export GOWORK=off ATLAS_NO_UPDATE_NOTIFIER=1
make --no-print-directory up >/dev/null
make --no-print-directory bin/atlas-v1.4.0 >/dev/null
set -a; source "${ENV_FILE:-.env.example}"; set +a

db="template_evidence"
docker compose -f platform/lite/compose.yaml --env-file "${ENV_FILE:-.env.example}" exec -T mysql \
  mysql -uroot -p"$MYSQL_ROOT_PASSWORD" -e "DROP DATABASE IF EXISTS $db; CREATE DATABASE $db;" 2>/dev/null
bin/atlas-v1.4.0 migrate apply --dir file://platform/template/service/migrations \
  --url "mysql://root:$MYSQL_ROOT_PASSWORD@127.0.0.1:$MYSQL_PORT/$db"

work="$(mktemp -d)"
trap 'kill "$pid" 2>/dev/null || true; rm -rf "$work"' EXIT
(cd platform/template/service && go build -o "$work/svc" ./cmd/template)
MYSQL_DSN="root:$MYSQL_ROOT_PASSWORD@tcp(127.0.0.1:$MYSQL_PORT)/$db" \
REDIS_QUEUE_ADDR="127.0.0.1:$REDIS_QUEUE_PORT" NATS_URL="nats://127.0.0.1:$NATS_PORT" \
OTEL_EXPORTER_OTLP_ENDPOINT="http://127.0.0.1:$OTLP_GRPC_PORT" OTEL_EXPORTER_OTLP_INSECURE=true \
HTTP_ADDR=127.0.0.1:18080 GRPC_ADDR=127.0.0.1:19090 DRAIN_DELAY=2s SHUTDOWN_TIMEOUT=10s \
  "$work/svc" >"$work/log.json" 2>&1 &
pid=$!

echo "1) readiness:"
for _ in $(seq 1 50); do curl -sf http://127.0.0.1:18080/readyz && break; sleep 0.2; done
echo

echo "2) API round trip:"
created=$(curl -sf -X POST http://127.0.0.1:18080/v1/items -H 'Content-Type: application/json' -d '{"name":"Sourdough bread"}')
echo "POST /v1/items -> $created"
id=$(python3 -c 'import json,sys; print(json.loads(sys.argv[1])["id"])' "$created")
echo "GET /v1/items/$id -> $(curl -sf "http://127.0.0.1:18080/v1/items/$id")"
echo "invalid input -> $(curl -s -o /dev/null -w '%{http_code}' -X POST http://127.0.0.1:18080/v1/items -d '{"name":""}')"

echo "3) the event went through the outbox, the consumer and the task worker:"
for _ in $(seq 1 50); do grep -q '"item indexed"' "$work/log.json" && break; sleep 0.2; done
grep '"item indexed"' "$work/log.json" | grep -F "$id"

echo "4) request logs carry trace_id:"
curl -s -o /dev/null http://127.0.0.1:18080/v1/items/missing-id
curl -s -o /dev/null -X POST http://127.0.0.1:18080/v1/items -d '{'
grep -c '"trace_id"' "$work/log.json" | sed 's/^/log lines with trace_id: /'

echo "5) SIGTERM: readiness fails while draining, then a clean exit:"
kill -TERM "$pid"
sleep 0.5
echo "readyz while draining -> $(curl -s -o /dev/null -w '%{http_code}' http://127.0.0.1:18080/readyz)"
wait "$pid" && echo "exit code 0"
grep -E '"msg":"(shutdown requested|stopped)"' "$work/log.json"
