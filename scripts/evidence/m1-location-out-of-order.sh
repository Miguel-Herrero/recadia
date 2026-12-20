#!/usr/bin/env bash
# AC: a position older than the one already stored for a courier never replaces it, whether it arrives in a later request, in the same batch, or concurrently.
set -euo pipefail
source scripts/lib/courier-location-service.sh
pid=""
work="$(mktemp -d)"
trap 'kill "$pid" 2>/dev/null || true; rm -rf "$work"' EXIT
cl_setup "$work"
cl_start

# Two places about 1.1 km apart. "where" says which one a courier is stored at.
A_LAT=40.4000; B_LAT=40.4100; LNG=-3.7000
where() { # <courier>: A, B or none, as seen by queries (radius 300 m around each place)
  for place in A B; do
    lat=$A_LAT; [[ $place == B ]] && lat=$B_LAT
    if [[ ",$(couriers_in "$(body_of "$(nearby "$lat" $LNG 300)")")," == *,"$1",* ]]; then echo "$place"; return; fi
  done
  echo none
}
stats() { python3 -c 'import json,sys; d=json.loads(sys.argv[1]); print(d["accepted"], d["stale"])' "$(body_of "$1")"; }

echo "1) a position from 10 s ago arrives after the position from 5 s ago: the later one stays:"
r=$(record "$(batch "$(position c1 $A_LAT $LNG "$(iso_ago 5)")")"); echo "  position at A, 5 s ago -> accepted/stale: $(stats "$r")"
r=$(record "$(batch "$(position c1 $B_LAT $LNG "$(iso_ago 10)")")"); echo "  position at B, 10 s ago -> accepted/stale: $(stats "$r")"
[[ "$(stats "$r")" == "0 1" ]]
[[ "$(where c1)" == A ]] || { echo "  c1 is at $(where c1), expected A"; exit 1; }
echo "  c1 is still at A"

echo
echo "2) a position with exactly the same time does not replace it either:"
t=$(iso_ago 8)
record "$(batch "$(position c2 $A_LAT $LNG "$t")")" >/dev/null
r=$(record "$(batch "$(position c2 $B_LAT $LNG "$t")")")
[[ "$(stats "$r")" == "0 1" ]]
[[ "$(where c2)" == A ]] || { echo "  c2 is at $(where c2), expected A"; exit 1; }
echo "  c2 is still at A"

echo
echo "3) a newer position does replace it:"
r=$(record "$(batch "$(position c1 $B_LAT $LNG "$(iso_ago 1)")")")
[[ "$(stats "$r")" == "1 0" ]]
[[ "$(where c1)" == B ]] || { echo "  c1 is at $(where c1), expected B"; exit 1; }
echo "  c1 moved to B"

echo
echo "4) out of order inside one batch: the newest wins, however the batch is ordered:"
r=$(record "$(batch "$(position c3 $B_LAT $LNG "$(iso_ago 2)")" "$(position c3 $A_LAT $LNG "$(iso_ago 9)")" "$(position c3 $A_LAT $LNG "$(iso_ago 6)")")")
echo "  accepted/stale: $(stats "$r")"
[[ "$(where c3)" == B ]] || { echo "  c3 is at $(where c3), expected B"; exit 1; }
echo "  c3 is at B, the position from 2 s ago"

echo
echo "5) concurrent requests, newest and oldest racing 30 times: the newest always wins:"
for round in $(seq 1 30); do
  c="race-$round"
  newest=$(iso_ago 1); oldest=$(iso_ago 20)
  record "$(batch "$(position "$c" $B_LAT $LNG "$newest")")" >"$work/new-$round" &
  p1=$!
  record "$(batch "$(position "$c" $A_LAT $LNG "$oldest")")" >"$work/old-$round" &
  p2=$!
  wait "$p1" "$p2"
  [[ "$(where "$c")" == B ]] || { echo "  round $round: $c ended at $(where "$c"), expected B; responses: $(cat "$work/new-$round") / $(cat "$work/old-$round")"; exit 1; }
done
echo "  30 of 30 rounds ended at the newest position"
