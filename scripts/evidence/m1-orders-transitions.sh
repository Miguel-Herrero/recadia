#!/usr/bin/env bash
# AC: only placed>accepted>preparing>picked up>delivered and cancel-before-delivery are allowed; every other pair of states is 409 and leaves the order unchanged.
set -euo pipefail
source scripts/lib/orders-service.sh
pid=""
work="$(mktemp -d)"
trap 'kill "$pid" 2>/dev/null || true; rm -rf "$work"' EXIT
orders_setup orders_evidence_transitions "$work"
orders_start

states=(placed accepted preparing picked_up delivered cancelled)
# The whole life of an order, written here and not read from the code under test.
legal=" placed>accepted accepted>preparing preparing>picked_up picked_up>delivered placed>cancelled accepted>cancelled preparing>cancelled picked_up>cancelled "

fail=0; n=0
for from in "${states[@]}"; do
  for to in "${states[@]}"; do
    n=$((n + 1))
    id=$(order_in_state "t-$from-$to" "$from")
    before=$(field "$(json_of "$(http "$ORDERS_URL/v1/orders/$id")")" state)
    [[ "$before" == "$from" ]] || { echo "setup: wanted $from, order is $before"; exit 1; }
    r=$(transition "$id" "$to" "evidence")
    after=$(field "$(json_of "$(http "$ORDERS_URL/v1/orders/$id")")" state)
    if [[ "$legal" == *" $from>$to "* ]]; then want=200; wantstate="$to"; else want=409; wantstate="$from"; fi
    got=$(status_of "$r")
    if [[ "$got" == "$want" && "$after" == "$wantstate" ]]; then
      echo "ok   $from -> $to: $got, order is $after"
    else
      echo "FAIL $from -> $to: got $got and state $after, want $want and $wantstate"; fail=1
    fi
  done
done
echo "checked $n pairs of states"
[[ "$n" == 36 && "$fail" == 0 ]]

echo "an unknown state is refused:"
id=$(order_in_state t-unknown placed)
r=$(transition "$id" teleported); echo "$r"
[[ "$(status_of "$r")" == 400 ]]
echo "an unknown order is not found:"
[[ "$(status_of "$(transition 00000000-0000-0000-0000-000000000000 accepted)")" == 404 ]]
