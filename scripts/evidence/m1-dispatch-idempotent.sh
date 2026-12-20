#!/usr/bin/env bash
# AC: the same "order accepted" event delivered twice does not start two rounds of offers.
set -euo pipefail
source scripts/lib/dispatch-service.sh
work="$(mktemp -d)"
trap 'dsp_stop_all; rm -rf "$work"' EXIT
dsp_setup "$work"
dsp_start_all

echo "1) the same event three times with no message id (so the bus keeps every copy), and once under another event id:"
dsp_sim -scenario idempotent | tee "$work/sim.txt"
order=$(grep -oE 'order idem-[0-9a-f]+' "$work/sim.txt" | head -1 | cut -d' ' -f2)

echo
echo "2) one order, one offer, one offer event, in the database too (a second look, not the proof):"
orders=$(dsp_sql "SELECT COUNT(*) FROM dispatch_orders WHERE id = '$order'")
offers=$(dsp_sql "SELECT COUNT(*) FROM offers WHERE order_id = '$order'")
events=$(dsp_sql "SELECT COUNT(*) FROM outbox WHERE aggregate_id = '$order' AND event_type = 'dispatch.offer.created.v1'")
echo "  $order: dispatch_orders=$orders offers=$offers offer events=$events"
[[ "$orders" == 1 && "$offers" == 1 && "$events" == 1 ]]

echo
echo "3) the same against a real database in go test: a repeat of the event, and the order under another event id:"
go test -C services/dispatch -count=1 -v -run 'TestDispatch/the_same_event_twice' ./internal/app/ 2>&1 | tee "$work/unit.txt" | grep -E '^\s*(--- |PASS|FAIL|ok)'
grep -q -- '--- PASS: TestDispatch/the_same_event_twice' "$work/unit.txt"
! grep -q -- '--- SKIP' "$work/unit.txt"
