#!/usr/bin/env bash
# AC: two concurrent requests for the same transition on one order: one wins, the other gets 409; transitions legal in turn both succeed.
set -euo pipefail
source scripts/lib/orders-service.sh
pid=""
work="$(mktemp -d)"
trap 'kill "$pid" 2>/dev/null || true; rm -rf "$work"' EXIT
orders_setup orders_evidence_concurrent "$work"
orders_start

echo "1) twelve concurrent 'accepted' on rounds of fresh orders: exactly one 200, the rest 409:"
for round in 1 2 3 4 5; do
  id=$(order_in_state "conc-$round" placed)
  jobs_pids=()
  for i in $(seq 1 12); do transition "$id" accepted >"$work/r$round-$i" & jobs_pids+=($!); done
  wait "${jobs_pids[@]}"  # not a bare wait: that would also wait for the service
  ok=$(cat "$work"/r$round-* | grep -c '^200 ' || true)
  conflict=$(cat "$work"/r$round-* | grep -c '^409 ' || true)
  events=$(mysql_query "SELECT COUNT(*) FROM outbox WHERE aggregate_id = '$id' AND event_type = 'orders.order.accepted.v1'")
  echo "round $round: 200 x$ok, 409 x$conflict, accepted events $events"
  [[ "$ok" == 1 && "$conflict" == 11 && "$events" == 1 ]] || { echo "FAIL"; exit 1; }
done

echo "2) 'accepted' racing 'cancelled': cancelled always wins in the end, accepted only if it ran first:"
for round in 1 2 3 4 5 6; do
  id=$(order_in_state "mix-$round" placed)
  transition "$id" accepted >"$work/m$round-a" &
  pa=$!
  transition "$id" cancelled "changed mind" >"$work/m$round-c" &
  wait "$pa" "$!"
  a=$(status_of "$(cat "$work/m$round-a")"); c=$(status_of "$(cat "$work/m$round-c")")
  state=$(mysql_query "SELECT state FROM orders WHERE id = '$id'")
  events=$(mysql_query "SELECT COUNT(*) FROM outbox WHERE aggregate_id = '$id'")
  echo "round $round: accepted -> $a, cancelled -> $c, final state $state, events $events"
  [[ "$c" == 200 && "$state" == cancelled ]] || { echo "FAIL"; exit 1; }
  if [[ "$a" == 200 ]]; then [[ "$events" == 3 ]]; else [[ "$a" == 409 && "$events" == 2 ]]; fi
done

echo "3) transitions legal in turn both succeed, one after the other:"
id=$(order_in_state conc-turn placed)
[[ "$(status_of "$(transition "$id" accepted)")" == 200 ]]
[[ "$(status_of "$(transition "$id" preparing)")" == 200 ]]
echo "placed -> accepted -> preparing: both 200"
