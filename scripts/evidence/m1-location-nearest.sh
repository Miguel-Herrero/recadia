#!/usr/bin/env bash
# AC: asking for couriers within a radius of a point returns them nearest first,
# and only those whose last position is under 30 s old. Invalid coordinates are
# rejected.
set -euo pipefail
source scripts/lib/location-service.sh
work="$(mktemp -d)"; trap 'location_stop; rm -rf "$work"' EXIT
location_setup "$work"
location_start
fail() { echo "  FAILED: $*"; exit 1; }
# Puerta del Sol, and points about 100 m, 300 m, 800 m and 3 km north of it.
lat=40.416775 lng=-3.703790
north() { python3 -c "print(round($lat + $1/111320, 6))"; }
now="$(now_utc)"
for c in "far 800" "near 100" "mid 300" "outside 3000"; do
  set -- $c
  [[ "$(report "$1" "$(north "$2")" "$lng" "$now" | cut -d' ' -f1)" == 200 ]] || fail "report $1"
done
echo "1) within 1 km of Sol, nearest first (sent: far 800 m, near 100 m, mid 300 m, outside 3 km):"
read -r status body <<<"$(nearby "lat=$lat&lng=$lng&radius_m=1000")"
echo "  $status: $(couriers "$body") ($(jq -r '[.couriers[].distance_m | round | tostring + " m"] | join(", ")' <<<"$body"))"
[[ "$(couriers "$body")" == "near mid far" ]] || fail "want near mid far"
read -r _ body <<<"$(nearby "lat=$lat&lng=$lng&radius_m=1000&limit=2")"
[[ "$(couriers "$body")" == "near mid" ]] || fail "limit=2: $(couriers "$body")"
echo "  ok, and limit=2 keeps the two nearest"

echo
echo "2) invalid coordinates and searches are rejected with 400:"
for q in "lat=91&lng=$lng&radius_m=100" "lat=$lat&lng=-181&radius_m=100" "lat=north&lng=$lng&radius_m=100" \
         "lat=$lat&lng=$lng&radius_m=0" "lat=$lat&lng=$lng"; do
  read -r status body <<<"$(nearby "$q")"
  echo "  $status $q: $(jq -r .error <<<"$body")"
  [[ "$status" == 400 ]] || fail "$q"
done
read -r status body <<<"$(report bad 95 "$lng" "$now")"
echo "  $status a position at latitude 95: $(jq -r .error <<<"$body")"
[[ "$status" == 400 ]] || fail "position at latitude 95"

echo
echo "3) only couriers whose last position is under 30 s old:"
echo "  'near' keeps sending every 5 s; the others stop. Waiting 32 s..."
for _ in $(seq 1 7); do report near "$(north 100)" "$lng" "$(now_utc)" >/dev/null; sleep 5; done
sleep 2
read -r _ body <<<"$(nearby "lat=$lat&lng=$lng&radius_m=1000")"
echo "  after 32 s: $(couriers "$body")"
[[ "$(couriers "$body")" == "near" ]] || fail "want only near"
echo "  ok"
