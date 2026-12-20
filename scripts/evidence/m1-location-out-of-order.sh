#!/usr/bin/env bash
# AC: a position older than the one already stored never replaces it.
set -euo pipefail
source scripts/lib/location-service.sh
work="$(mktemp -d)"; trap 'location_stop; rm -rf "$work"' EXIT
location_setup "$work"
location_start
fail() { echo "  FAILED: $*"; exit 1; }
lat=40.416775 lng=-3.703790
where() { read -r _ b <<<"$(nearby "lat=$lat&lng=$lng&radius_m=5000")"; jq -r '.couriers[] | select(.courier_id == "c1") | "\(.lat),\(.lng) sent \(.at)"' <<<"$b"; }
t1="$(ago 10)" t2="$(ago 5)" t3="$(now_utc)"
echo "1) the position sent 5 s ago arrives first:"
read -r status body <<<"$(report c1 40.420000 "$lng" "$t2")"; echo "  $status $body"
echo "2) then the one sent 10 s ago, late:"
read -r status body <<<"$(report c1 40.430000 "$lng" "$t1")"; echo "  $status $body"
[[ "$(jq .stale <<<"$body")" == 1 ]] || fail "the older position was not reported stale"
echo "  stored: $(where)"
[[ "$(where)" == 40.42* ]] || fail "the older position replaced the newer"
echo "3) the 5 s one again (a retry):"
read -r status body <<<"$(report c1 40.440000 "$lng" "$t2")"; echo "  $status $body"
[[ "$(jq .stale <<<"$body")" == 1 && "$(where)" == 40.42* ]] || fail "a retry with the same time replaced it"
echo "4) a newer one replaces it:"
read -r status body <<<"$(report c1 40.410000 "$lng" "$t3")"; echo "  $status $body"
echo "  stored: $(where)"
[[ "$(where)" == 40.41* ]] || fail "the newer position did not replace it"
echo "  ok"
