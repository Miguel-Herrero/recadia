#!/usr/bin/env bash
# AC: the same Idempotency-Key with the same body returns the first order (200); with a different body it is refused with 422 naming the conflict, and nothing is created.
set -euo pipefail
source scripts/lib/orders-service.sh
pid=""
work="$(mktemp -d)"
trap 'kill "$pid" 2>/dev/null || true; rm -rf "$work"' EXIT
orders_setup orders_evidence_mismatch "$work"
orders_start

echo "1) placing an order:"
first=$(place key-A); echo "$first"
[[ "$(status_of "$first")" == 201 ]] || { echo "want 201 for the first request"; exit 1; }
id=$(field "$(json_of "$first")" id)

echo "2) the same key and the same body returns the first order:"
same=$(place key-A); echo "$same"
[[ "$(status_of "$same")" == 200 ]] || { echo "want 200 for the same request"; exit 1; }
[[ "$(field "$(json_of "$same")" id)" == "$id" ]] || { echo "the replay returned another order"; exit 1; }

echo "3) the same key with a different body is refused:"
other_body='{"shop_id":"shop-1","customer_id":"customer-2","city":"madrid","pickup":{"lat":40.4168,"lng":-3.7038},"dropoff":{"lat":40.4300,"lng":-3.6800}}'
refused=$(http -X POST "$ORDERS_URL/v1/orders" -H 'Idempotency-Key: key-A' -H 'Content-Type: application/json' -d "$other_body")
echo "$refused"
[[ "$(status_of "$refused")" == 422 ]] || { echo "want 422 for a different body"; exit 1; }
[[ "$(field "$(json_of "$refused")" error)" == *"Idempotency-Key"* ]] || { echo "the error must name the conflict"; exit 1; }
[[ "$(field "$(json_of "$refused")" id)" == "" ]] || { echo "a refused request must not return an order"; exit 1; }

echo "4) nothing was created, and the first order is untouched:"
rows=$(mysql_query "SELECT COUNT(*) FROM orders")
events=$(mysql_query "SELECT COUNT(*) FROM outbox")
customer=$(mysql_query "SELECT customer_id FROM orders WHERE id = '$id'")
echo "orders: $rows, events: $events, customer of the first order: $customer"
[[ "$rows" == 1 && "$events" == 1 && "$customer" == customer-1 ]] || { echo "want 1 order, 1 event, first order unchanged"; exit 1; }
