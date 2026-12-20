#!/usr/bin/env bash
# AC: 450 couriers sending a position every 4 s for 5 minutes: 99% of positions can be queried within 2 s of being received, and fewer than 0.1% are lost.
set -euo pipefail
source scripts/lib/courier-location-service.sh
pid=""
work="$(mktemp -d)"
trap 'kill "$pid" 2>/dev/null || true; rm -rf "$work"' EXIT
cl_setup "$work"
cl_start

echo "1) the simulated city (450 couriers, 4 s, 5 minutes) against the service; every position is queried right after it is sent:"
# locsim exits non-zero when more than 0.1% are lost, fewer than 99% are queryable within 2 s,
# or an accepted position is missing from the event stream.
"$work/locsim" -url "$CL_URL" -nats "nats://127.0.0.1:$NATS_PORT" \
  -couriers 450 -interval 4s -duration 5m -budget 2s -max-loss 0.001

echo
echo "2) the service stayed healthy under that load:"
curl -sf "$CL_URL/readyz" >/dev/null && echo "  GET /readyz -> 200"
