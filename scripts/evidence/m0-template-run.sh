#!/usr/bin/env bash
# AC: the template runs against the lite profile: readiness, an API round trip,
# the event through the outbox and the task worker, logs with trace_id, and a
# graceful shutdown on SIGTERM.
set -euo pipefail
source scripts/lib/template-service.sh
TEMPLATE_ENV=()
pid=""

work="$(mktemp -d)"
trap 'kill "$pid" 2>/dev/null || true; rm -rf "$work"' EXIT
start_template template_evidence "$work"

echo "1) readiness:"
curl -sf http://127.0.0.1:18080/readyz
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
