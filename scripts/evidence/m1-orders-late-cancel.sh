#!/usr/bin/env bash
# AC: cancelling after pickup needs a reason and is recorded as a cancellation with cost; cancelling earlier costs nothing.
set -euo pipefail
source scripts/lib/orders-service.sh
pid=""
work="$(mktemp -d)"
trap 'kill "$pid" 2>/dev/null || true; rm -rf "$work"' EXIT
orders_setup orders_evidence_late_cancel "$work"
orders_start

echo "1) after pickup, no reason: refused, order unchanged:"
id=$(order_in_state late-1 picked_up)
r=$(transition "$id" cancelled); echo "$r"
[[ "$(status_of "$r")" == 400 ]]
[[ "$(mysql_query "SELECT state FROM orders WHERE id = '$id'")" == picked_up ]]
r=$(transition "$id" cancelled "   "); [[ "$(status_of "$r")" == 400 ]]

echo "2) after pickup, with a reason: cancelled, with cost:"
r=$(transition "$id" cancelled "customer unreachable"); echo "$r"
[[ "$(status_of "$r")" == 200 ]]
[[ "$(field "$(json_of "$r")" cancelled_with_cost)" == True ]]
echo "stored: $(mysql_query "SELECT state, cancelled_with_cost, cancel_reason FROM orders WHERE id = '$id'")"
[[ "$(mysql_query "SELECT state, cancelled_with_cost, cancel_reason FROM orders WHERE id = '$id'")" == $'cancelled\t1\tcustomer unreachable' ]]
echo "event: $(mysql_query "SELECT event_type, JSON_EXTRACT(payload, '$.with_cost'), JSON_EXTRACT(payload, '$.reason') FROM outbox WHERE aggregate_id = '$id' AND event_type = 'orders.order.cancelled.v1'")"
[[ "$(mysql_query "SELECT JSON_EXTRACT(payload, '$.with_cost') FROM outbox WHERE aggregate_id = '$id' AND event_type = 'orders.order.cancelled.v1'")" == true ]]

echo "3) before pickup, no reason needed and no cost:"
id=$(order_in_state late-2 preparing)
r=$(transition "$id" cancelled); echo "$r"
[[ "$(status_of "$r")" == 200 ]]
[[ "$(mysql_query "SELECT cancelled_with_cost FROM orders WHERE id = '$id'")" == 0 ]]

echo "4) a delivered order cannot be cancelled:"
id=$(order_in_state late-3 delivered)
[[ "$(status_of "$(transition "$id" cancelled "too late")")" == 409 ]]
