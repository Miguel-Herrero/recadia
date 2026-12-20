#!/usr/bin/env bash
# AC: couriers within a radius come back nearest first and only if their last position was received under 30 s ago; invalid coordinates are rejected.
set -euo pipefail
source scripts/lib/courier-location-service.sh
pid=""
work="$(mktemp -d)"
trap 'kill "$pid" 2>/dev/null || true; rm -rf "$work"' EXIT
cl_setup "$work"
cl_start

now=$(iso_ago 0)
# 0.0009 degrees of latitude is about 100 m. The courier ids are not in distance order on purpose.
centre_lat=40.4000; centre_lng=-3.7000
echo "1) three couriers 100, 200 and 300 m north of the point, one 2 km away; ask within 250 m:"
r=$(record "$(batch \
  "$(position c-300m 40.40270 -3.7000 "$now")" \
  "$(position c-100m 40.40090 -3.7000 "$now")" \
  "$(position c-2km  40.41800 -3.7000 "$now")" \
  "$(position c-200m 40.40180 -3.7000 "$now")")")
[[ "$(status_of "$r")" == 200 ]] || { echo "record -> $r"; exit 1; }
got=$(couriers_in "$(body_of "$(nearby $centre_lat $centre_lng 250)")")
echo "  within 250 m: $got"
[[ "$got" == "c-100m,c-200m" ]] || { echo "  expected c-100m,c-200m, nearest first, nothing beyond 250 m"; exit 1; }
got=$(couriers_in "$(body_of "$(nearby $centre_lat $centre_lng 500)")")
echo "  within 500 m: $got"
[[ "$got" == "c-100m,c-200m,c-300m" ]] || { echo "  expected c-100m,c-200m,c-300m"; exit 1; }
body=$(body_of "$(nearby $centre_lat $centre_lng 500)")
python3 -c '
import json, sys
d = [c["distance_m"] for c in json.loads(sys.argv[1])["couriers"]]
assert d == sorted(d) and 90 < d[0] < 110 and 290 < d[2] < 310, d
print("  distances (m):", [round(x) for x in d])' "$body"

echo
echo "2) a courier silent for 25 s (on the service's clock) is returned; once the silence passes 30 s it is gone. recorded_at is the current time throughout:"
r=$(record "$(batch "$(position fresh-25s 40.4001 -3.7000 "$(iso_ago 0)")")")
[[ "$(status_of "$r")" == 200 ]] || { echo "record -> $r"; exit 1; }
sleep 25
got=$(couriers_in "$(body_of "$(nearby $centre_lat $centre_lng 250)")")
echo "  25 s of silence, within 250 m: $got"
[[ ",$got," == *,fresh-25s,* ]] || { echo "  expected fresh-25s present"; exit 1; }
sleep 7
got=$(couriers_in "$(body_of "$(nearby $centre_lat $centre_lng 250)")")
echo "  32 s of silence: $got"
[[ ",$got," != *,fresh-25s,* ]] || { echo "  fresh-25s has been silent for over 30 s and is still returned"; exit 1; }

echo
echo "3) a newer position makes a courier current again:"
r=$(record "$(batch "$(position fresh-25s 40.4001 -3.7000 "$(iso_ago 0)")")")
[[ "$(status_of "$r")" == 200 ]] || { echo "record -> $r"; exit 1; }
[[ ",$(couriers_in "$(body_of "$(nearby $centre_lat $centre_lng 250)")")," == *,fresh-25s,* ]]
echo "  fresh-25s is back"

echo
echo "4) invalid coordinates and queries are rejected with 400, and a batch with one bad position stores none of it:"
expect_400() { # <description> <status and body>
  [[ "$(status_of "$2")" == 400 ]] || { echo "  $1 -> $2 (wanted 400)"; exit 1; }
  echo "  $1 -> 400"
}
now=$(iso_ago 0)
expect_400 "latitude 91"          "$(record "$(batch "$(position bad 91 0 "$now")")")"
expect_400 "latitude -91"         "$(record "$(batch "$(position bad -91 0 "$now")")")"
expect_400 "longitude 181"        "$(record "$(batch "$(position bad 0 181 "$now")")")"
expect_400 "longitude -181"       "$(record "$(batch "$(position bad 0 -181 "$now")")")"
expect_400 "no coordinates"       "$(record '{"positions":[{"courier_id":"bad","recorded_at":"'"$now"'"}]}')"
expect_400 "coordinates as text"  "$(record '{"positions":[{"courier_id":"bad","lat":"x","lng":"y","recorded_at":"'"$now"'"}]}')"
expect_400 "no courier"           "$(record "$(batch "$(position '' 40 -3 "$now")")")"
expect_400 "time in the future"   "$(record "$(batch "$(position bad 40 -3 "$(iso_ago -3600)")")")"
expect_400 "query latitude 91"    "$(nearby 91 0 100)"
expect_400 "query longitude 181"  "$(nearby 0 181 100)"
expect_400 "query radius 0"       "$(nearby 40.4 -3.7 0)"
expect_400 "query radius -5"      "$(nearby 40.4 -3.7 -5)"
expect_400 "query radius 100 km"  "$(nearby 40.4 -3.7 100000)"
expect_400 "mixed batch"          "$(record "$(batch "$(position good-but-rejected 40.4005 -3.7000 "$now")" "$(position bad 95 0 "$now")")")"
got=$(couriers_in "$(body_of "$(nearby $centre_lat $centre_lng 1000)")")
[[ ",$got," != *,good-but-rejected,* && ",$got," != *,bad,* ]] || { echo "  a rejected batch left a courier behind: $got"; exit 1; }
echo "  nothing from the rejected batches was stored"
