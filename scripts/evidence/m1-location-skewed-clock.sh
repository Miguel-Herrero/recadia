#!/usr/bin/env bash
# AC: a courier whose phone clock is 2 minutes behind is visible while reporting and gone within 30 s of their last position (service clock); a position is deleted within 1 hour of when the service received it, whatever its recorded_at says, and a late position with an older recorded_at never replaces a newer one.
set -euo pipefail
source scripts/lib/courier-location-service.sh
pid=""
work="$(mktemp -d)"
trap 'kill "$pid" 2>/dev/null || true; rm -rf "$work"' EXIT
cl_setup "$work"
# Retention 40 s, swept every 2 s: the one hour limit, scaled down.
cl_start POSITION_RETENTION=40s SWEEP_INTERVAL=2s

LAT=40.4000; LNG=-3.7000
present() { [[ ",$(couriers_in "$(body_of "$(nearby $LAT $LNG 500)")")," == *,"$1",* ]]; }

echo "1) a phone whose clock is 2 minutes slow, reporting every 4 s for 12 s, is visible throughout:"
for i in 1 2 3 4; do
  r=$(record "$(batch "$(position slow-phone 40.4001 -3.7000 "$(iso_ago 120)")")")
  [[ "$(status_of "$r")" == 200 ]] || { echo "  record -> $r"; exit 1; }
  present slow-phone || { echo "  slow-phone is not returned after report $i"; exit 1; }
  echo "  report $i (recorded_at 120 s ago): returned"
  [[ $i == 4 ]] || sleep 4
done
# The phone's clock is slow but keeps moving, so each recorded_at is newer than the last.

echo
echo "2) after the last position the courier is gone within 30 s on the service's clock:"
start=$SECONDS
present slow-phone || { echo "  not visible right after the last report"; exit 1; }
while present slow-phone; do
  (( SECONDS - start <= 31 )) || { echo "  still returned 31 s after the last position"; exit 1; }
  sleep 1
done
gone=$((SECONDS - start))
echo "  gone after about $gone s of silence"
(( gone >= 25 )) || { echo "  disappeared after $gone s, before 30 s: visibility is not following the receive time"; exit 1; }

echo
echo "3) deletion follows the receive time: a position with a recorded_at one hour in the past is still stored 20 s after it arrived, and deleted within retention (40 s) plus one sweep:"
r=$(record "$(batch "$(position old-clock 40.4002 -3.7000 "$(iso_ago 3600)")")")
[[ "$(status_of "$r")" == 200 ]] || { echo "  record -> $r"; exit 1; }
in_storage() { [[ "$(cl_redis ZSCORE '{courier-location}:recv' old-clock | tr -d '\r')" != "" ]]; }
sleep 20
in_storage || { echo "  deleted before its retention ended: deletion follows recorded_at"; exit 1; }
echo "  at 20 s it is still stored"
start=$SECONDS
until ! in_storage; do
  (( SECONDS - start < 30 )) || { echo "  still stored long after retention"; exit 1; }
  sleep 1
done
echo "  deleted about $((20 + SECONDS - start)) s after it arrived"
[[ "$(cl_redis ZSCORE '{courier-location}:seen' old-clock | tr -d '\r')" == "" ]]
[[ "$(cl_redis GEOPOS '{courier-location}:geo' old-clock | tr -d '\r')" == "" ]]
echo "  none of the three indexes holds it"

echo
echo "3b) a position written the old way, with no receive time, is deleted too:"
cl_redis GEOADD '{courier-location}:geo' -3.7 40.4 legacy >/dev/null
cl_redis ZADD '{courier-location}:seen' "$(( $(date +%s) * 1000 ))" legacy >/dev/null
start=$SECONDS
until [[ "$(cl_redis ZSCORE '{courier-location}:seen' legacy | tr -d '\r')" == "" ]]; do
  (( SECONDS - start < 15 )) || { echo "  the position with no receive time was never swept"; exit 1; }
  sleep 1
done
[[ "$(cl_redis GEOPOS '{courier-location}:geo' legacy | tr -d '\r')" == "" ]]
echo "  swept within $((SECONDS - start)) s"

echo
echo "4) a late position with an older recorded_at never replaces a newer one:"
r=$(record "$(batch "$(position ordered 40.4003 -3.7000 "$(iso_ago 10)")")")
[[ "$(status_of "$r")" == 200 ]] || { echo "  record -> $r"; exit 1; }
sleep 1
r=$(record "$(batch "$(position ordered 40.4090 -3.7000 "$(iso_ago 60)")")")
[[ "$(status_of "$r")" == 200 ]] || { echo "  record -> $r"; exit 1; }
python3 -c '
import json, sys
c = [c for c in json.loads(sys.argv[1])["couriers"] if c["courier_id"] == "ordered"]
assert len(c) == 1, "ordered is not returned"
assert abs(c[0]["lat"] - 40.4003) < 1e-4, "the older position replaced the newer: %s" % c[0]
print("  still at the newer position")' "$(body_of "$(nearby $LAT $LNG 2000)")"
