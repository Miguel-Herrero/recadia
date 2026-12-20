#!/usr/bin/env bash
# AC: a courier who stops sending disappears from queries within 30 s, their position is deleted from storage (Redis and the event stream) within 1 hour, and positions never appear in logs.
set -euo pipefail
source scripts/lib/courier-location-service.sh
pid=""
work="$(mktemp -d)"
trap 'kill "$pid" 2>/dev/null || true; rm -rf "$work"' EXIT
cl_setup "$work"

echo "1) the defaults cannot keep a position for an hour, and a configuration that could does not start:"
cl_start LOG_LEVEL=debug
grep -q '"retention":"30m0s"' "$work/log.json" && grep -q '"sweep_interval":"1m0s"' "$work/log.json"
echo "  defaults: retention 30m, swept every 1m (31m at most)"
cl_stop
if env REDIS_ADDR="127.0.0.1:$REDIS_CACHE_PORT" NATS_URL="nats://127.0.0.1:$NATS_PORT" HTTP_ADDR=127.0.0.1:18082 GRPC_ADDR=127.0.0.1:19092 \
  POSITION_RETENTION=2h "$work/svc" >"$work/refused.log" 2>&1; then
  echo "  POSITION_RETENTION=2h was accepted"; exit 1
fi
grep -q 'must not exceed 1h' "$work/refused.log"
echo "  POSITION_RETENTION=2h -> refuses to start"

echo
echo "2) the event stream, the other copy of a position, expires within an hour and is not written to disk:"
cl_start LOG_LEVEL=debug
curl -sf "http://127.0.0.1:$NATS_MONITOR_PORT/jsz?streams=true&config=true&accounts=true" | python3 -c '
import json, sys
d = json.load(sys.stdin)
streams = [s for a in d.get("account_details", []) for s in a.get("stream_detail", []) if s["name"] == "COURIER_LOCATION"]
assert streams, "stream COURIER_LOCATION not found"
cfg = streams[0]["config"]
age_min = cfg["max_age"] / 6e10
print("  stream COURIER_LOCATION: max age %.0f min, storage %s" % (age_min, cfg["storage"]))
assert 0 < cfg["max_age"] <= 3600e9, "max age over an hour"
assert cfg["storage"] == "memory"'
cl_stop

echo
echo "3) with retention 40 s swept every 2 s: the courier leaves queries after 30 s, and storage after 40 s:"
cl_start LOG_LEVEL=debug POSITION_RETENTION=40s SWEEP_INTERVAL=2s
# Distinctive numbers, so a grep can tell whether a position reached the logs.
LAT=40.123457; LNG=-3.654322; BAD_LAT=88.987655
r=$(record "$(batch "$(position retention-1 $LAT $LNG "$(iso_ago 0)")")")
[[ "$(status_of "$r")" == 200 ]] || { echo "record -> $r"; exit 1; }
record "$(batch "$(position retention-bad $BAD_LAT $LNG "$(iso_ago 0)")")" >/dev/null   # rejected: must not be logged either
[[ "$(cl_redis ZCARD '{courier-location}:seen' | tr -d '\r')" -ge 1 ]]
python3 - "$CL_URL" "$LAT" "$LNG" <<'PY'
import json, sys, time, urllib.request
url, lat, lng = sys.argv[1], float(sys.argv[2]), float(sys.argv[3])
def present():
    req = urllib.request.Request(url + "/v1/couriers/nearby", method="POST", headers={"Content-Type": "application/json"},
                                 data=json.dumps({"lat": lat, "lng": lng, "radius_m": 100}).encode())
    with urllib.request.urlopen(req, timeout=5) as r:
        return any(c["courier_id"] == "retention-1" for c in json.load(r)["couriers"])
start = time.monotonic()
assert present(), "the courier is not found right after sending"
while present():
    if time.monotonic() - start > 31:
        sys.exit("the courier is still returned after 31 s")
    time.sleep(0.1)
gone = time.monotonic() - start
print("  left the query results after %.1f s" % gone)
assert 28 <= gone <= 30.6, "expected to leave after about 30 s, left after %.1f s" % gone
PY

# Storage: still there at 35 s (within retention), gone by 40 s + one sweep + margin.
in_storage() { [[ "$(cl_redis ZSCORE '{courier-location}:seen' retention-1 | tr -d '\r')" != "" ]]; }
in_storage || { echo "  the position was deleted before its retention ended"; exit 1; }
echo "  at about 31 s it is still stored (retention is 40 s)"
start=$SECONDS
until ! in_storage; do
  (( SECONDS - start < 20 )) || { echo "  still stored 20 s after it should have been deleted"; exit 1; }
  sleep 1
done
echo "  deleted from storage after about $((31 + SECONDS - start)) s"
[[ "$(cl_redis ZSCORE '{courier-location}:seen' retention-1 | tr -d '\r')" == "" ]]
[[ "$(cl_redis GEOPOS '{courier-location}:geo' retention-1 | tr -d '\r')" == "" ]]
echo "  neither the time index nor the geographic index holds it"

echo
echo "4) positions never appear in logs (debug level, valid and rejected positions, queries):"
nearby $LAT $LNG 100 >/dev/null
cl_stop
# The detector must be able to fail: it finds a position in a line that holds one.
echo "{\"msg\":\"x\",\"lat\":$LAT}" | grep -q -e "$LAT"
lines=$(wc -l <"$work/log.json" | tr -d ' ')
for needle in "$LAT" "${LAT#40.}" "${LNG#-}" "$BAD_LAT" retention-1; do
  if grep -q -e "$needle" "$work/log.json"; then echo "  '$needle' found in the logs:"; grep -e "$needle" "$work/log.json" | head -3; exit 1; fi
done
echo "  $lines log lines from the run; none holds the coordinates or the courier"
