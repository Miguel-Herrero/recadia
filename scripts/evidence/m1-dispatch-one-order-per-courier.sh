#!/usr/bin/env bash
# AC: a courier never holds two open offers or two assignments at once, even with many orders and few couriers at the same moment.
set -euo pipefail
source scripts/lib/dispatch-service.sh
work="$(mktemp -d)"
trap 'dsp_stop_all; rm -rf "$work"' EXIT
dsp_setup "$work"
dsp_start_all
dsp_start_replica 2

echo "1) two dispatch replicas, 5 couriers, 60 orders accepted at the same moment, every offer accepted at once."
echo "   The sim judges from the bus: one assignment per courier, no courier offered anything while busy."
dsp_sim -scenario exclusive -dispatch http://127.0.0.1:18083,http://127.0.0.1:18084 -order-count 60 -fleet 5

echo
echo "2) the database agrees (a second look, not the proof):"
two=$(dsp_sql "SELECT COUNT(*) FROM (SELECT f.courier_id FROM offers f JOIN dispatch_orders o ON o.id = f.order_id
                WHERE f.status IN ('open','accepted') AND o.state <> 'closed' GROUP BY f.courier_id HAVING COUNT(*) > 1) t")
held=$(dsp_sql "SELECT COUNT(*) FROM courier_holds")
assigned=$(dsp_sql "SELECT COUNT(*) FROM dispatch_orders WHERE state = 'assigned'")
echo "  couriers with two open offers or assignments on orders not yet delivered: $two; couriers held: $held; orders assigned: $assigned"
# One courier delivered during the scenario and got a new offer: 5 couriers held, 4 orders assigned, 1 offer open.
[[ "$two" == 0 && "$held" == 5 ]]

echo
echo "3) the same at much higher contention, four replicas of the loop at once, against a real MySQL (go test, race detector):"
go test -C services/dispatch -race -count=1 -v -run 'TestDispatch/a_courier_never_holds' ./internal/app/ 2>&1 | tee "$work/unit.txt" | grep -E '^\s*(--- |PASS|FAIL|ok)'
grep -q -- '--- PASS: TestDispatch/a_courier_never_holds' "$work/unit.txt"
! grep -q -- '--- SKIP' "$work/unit.txt"
