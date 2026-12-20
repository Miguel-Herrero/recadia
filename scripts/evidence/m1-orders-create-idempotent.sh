#!/usr/bin/env bash
# AC: an order is placed through the API; the same Idempotency-Key twice returns the same order and stores one.
set -euo pipefail
source scripts/lib/orders-service.sh
pid=""
work="$(mktemp -d)"
trap 'kill "$pid" 2>/dev/null || true; rm -rf "$work"' EXIT
orders_setup orders_evidence_create "$work"
orders_start

echo "1) placing an order:"
first=$(place key-A); echo "$first"
[[ "$(status_of "$first")" == 201 ]] || { echo "want 201 for the first request"; exit 1; }
id=$(field "$(json_of "$first")" id)
[[ "$(field "$(json_of "$first")" state)" == placed ]] || { echo "a new order must be placed"; exit 1; }

echo "2) the same key again returns the same order:"
second=$(place key-A); echo "$second"
[[ "$(status_of "$second")" == 200 ]] || { echo "want 200 for the replay"; exit 1; }
[[ "$(field "$(json_of "$second")" id)" == "$id" ]] || { echo "the replay returned another order"; exit 1; }

echo "3) many concurrent requests with one key still store one order:"
jobs_pids=()
for i in $(seq 1 10); do place key-B >"$work/b$i" & jobs_pids+=($!); done
wait "${jobs_pids[@]}"  # not a bare wait: that would also wait for the service
ids=$(cat "$work"/b* | while read -r _ body; do field "$body" id; done | sort -u | wc -l | tr -d ' ')
created=$(cat "$work"/b* | grep -c '^201 ' || true)
echo "distinct ids: $ids, created (201): $created"
[[ "$ids" == 1 && "$created" == 1 ]] || { echo "want one order created and returned to all"; exit 1; }

echo "4) the database holds one row per key:"
rows=$(mysql_query "SELECT COUNT(*) FROM orders WHERE idempotency_key IN ('key-A','key-B')")
echo "rows for key-A and key-B: $rows"
[[ "$rows" == 2 ]] || { echo "want 2 rows"; exit 1; }

echo "5) another key is another order; no key or a bad body is refused:"
other=$(place key-C)
[[ "$(field "$(json_of "$other")" id)" != "$id" ]] || { echo "a new key must make a new order"; exit 1; }
echo "no key -> $(curl -s -o /dev/null -w '%{http_code}' -X POST "$ORDERS_URL/v1/orders" -d "$ORDERS_BODY")"
echo "bad coordinates -> $(curl -s -o /dev/null -w '%{http_code}' -X POST "$ORDERS_URL/v1/orders" -H 'Idempotency-Key: key-D' -d '{"shop_id":"s","customer_id":"c","city":"madrid","pickup":{"lat":200,"lng":0},"dropoff":{"lat":0,"lng":0}}')"
[[ "$(curl -s -o /dev/null -w '%{http_code}' -X POST "$ORDERS_URL/v1/orders" -d "$ORDERS_BODY")" == 400 ]]
[[ "$(curl -s -o /dev/null -w '%{http_code}' -X POST "$ORDERS_URL/v1/orders" -H 'Idempotency-Key: key-D' -d '{"shop_id":"s","customer_id":"c","city":"madrid","pickup":{"lat":200,"lng":0},"dropoff":{"lat":0,"lng":0}}')" == 400 ]]
