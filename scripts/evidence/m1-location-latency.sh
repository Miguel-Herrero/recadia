#!/usr/bin/env bash
# AC: at simulated scale (450 couriers, one position every 4 s each, about 112 a
# second) for 5 minutes, 99% of positions can be queried within 2 s of being
# received, and fewer than 0.1% are lost.
set -euo pipefail
source scripts/lib/location-service.sh
work="$(mktemp -d)"; trap 'location_stop; rm -rf "$work"' EXIT
location_setup "$work"
location_start
(cd tools && GOWORK=off go build -o "$work/load" ./cmd/locationload)
echo "450 couriers, one position every 4 s, for 5 minutes; each position is looked for right after it is sent:"
out="$("$work/load" -url "$LOCATION_URL" -couriers 450 -interval 4s -duration 5m -limit 2s)"
jq -r '"  sent \(.sent) (\(.per_second | . * 10 | round / 10) a second), lost \(.lost)\n  queryable after: p50 \(.p50_ms) ms, p99 \(.p99_ms) ms, max \(.max_ms) ms\n  within 2 s: \(.within_limit_ratio * 10000 | round / 100)%"' <<<"$out"
jq -e '.per_second >= 100' <<<"$out" >/dev/null || { echo "  FAILED: under 100 positions a second, not the simulated scale"; exit 1; }
jq -e '.within_limit_ratio >= 0.99' <<<"$out" >/dev/null || { echo "  FAILED: under 99% within 2 s"; exit 1; }
jq -e '.lost / .sent < 0.001' <<<"$out" >/dev/null || { echo "  FAILED: 0.1% or more lost"; exit 1; }
echo "  ok"
