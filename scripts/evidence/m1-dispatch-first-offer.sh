#!/usr/bin/env bash
# AC: with couriers nearby, 99% of accepted orders get their first offer within 30 s of the shop accepting, over a 10-minute run.
set -euo pipefail
source scripts/lib/dispatch-service.sh
work="$(mktemp -d)"
trap 'dsp_stop_all; rm -rf "$work"' EXIT
dsp_setup "$work"
dsp_start_all

echo "1) a city for 10 minutes: 40 couriers reporting every 4 s, a shop accepting an order every 5 s;"
echo "   most offers are accepted, some rejected, some left to expire; accepted orders are delivered."
echo "   The sim times the shop's accept (orders service) to the first offer announced on the bus, which is"
echo "   what a courier's phone would see, so the outbox and the bus count against the 30 s."
dsp_sim -scenario load -couriers 40 -duration 10m -order-every 5s -target 30s -share 0.99

echo
echo "2) dispatch stayed healthy under that load:"
curl -sf "http://127.0.0.1:18083/readyz" >/dev/null && echo "  GET /readyz -> 200"
if grep -q '"level":"ERROR"' "$work/dispatch1.log"; then
  echo "  dispatch logged errors:"; grep '"level":"ERROR"' "$work/dispatch1.log" | head -5; exit 1
fi
echo "  no ERROR line in dispatch's log"
