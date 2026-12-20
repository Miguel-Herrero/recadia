#!/usr/bin/env bash
# AC: a rejected or expired offer goes to the next nearest courier, and the same courier is never asked twice for the same order.
set -euo pipefail
source scripts/lib/dispatch-service.sh
work="$(mktemp -d)"
trap 'dsp_stop_all; rm -rf "$work"' EXIT
dsp_setup "$work"
dsp_start_all OFFER_TTL=6s

echo "1) six couriers 100 to 600 m from the pickup; the nearest rejects, the next lets its offer expire (6 s), and so on:"
dsp_sim -scenario retry

echo
echo "2) the same rules, against a real database, with the clock moved by the test:"
go test -C services/dispatch -count=1 -v -run 'TestDispatch/a_rejected_or_expired' ./internal/app/ 2>&1 | tee "$work/unit.txt" | grep -E '^\s*(--- |PASS|FAIL|ok)'
grep -q -- '--- PASS: TestDispatch/a_rejected_or_expired' "$work/unit.txt"
! grep -q -- '--- SKIP' "$work/unit.txt"
