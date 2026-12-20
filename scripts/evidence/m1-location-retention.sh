#!/usr/bin/env bash
# AC: a courier who stops sending disappears from queries within 30 s, and their
# position is deleted from storage within 1 hour. Positions never appear in logs.
# Storage is checked with a 45 s retention, so the run takes a minute; the
# 1-hour default is checked in the service's configuration.
set -euo pipefail
source scripts/lib/location-service.sh
work="$(mktemp -d)"; trap 'location_stop; rm -rf "$work"' EXIT
location_setup "$work"
location_start RETENTION=45s JANITOR_INTERVAL=5s LOG_LEVEL=debug
fail() { echo "  FAILED: $*"; exit 1; }
lat=40.123457 lng=-3.654329   # unusual digits, to look for them in the logs
start=$(date +%s)
[[ "$(report gone "$lat" "$lng" "$(now_utc)" | cut -d' ' -f1)" == 200 ]] || fail report
echo "1) a courier sends one position and stops:"
gone_after=""
while (( $(date +%s) - start < 60 )); do
  read -r _ body <<<"$(nearby "lat=$lat&lng=$lng&radius_m=100")"
  if [[ -z "$(couriers "$body")" ]]; then gone_after=$(( $(date +%s) - start )); break; fi
  sleep 1
done
echo "  gone from queries after ${gone_after:-more than 60} s"
[[ -n "$gone_after" && "$gone_after" -le 31 ]] || fail "not gone within 30 s"
[[ "$gone_after" -ge 29 ]] || fail "gone too early ($gone_after s)"

echo
echo "2) its position is deleted from storage within the retention (45 s here):"
echo "  still stored at ${gone_after} s: $(valkey ZSCORE '{courier-location}:received' gone | tr -d '\n' | sed 's/^$/no/;s/^[0-9.e+]*$/yes/')"
deleted_after=""
while (( $(date +%s) - start < 70 )); do
  if [[ -z "$(valkey ZSCORE '{courier-location}:received' gone)" && -z "$(valkey GEOPOS '{courier-location}:geo' gone | tr -d '\n')" ]]; then
    deleted_after=$(( $(date +%s) - start )); break
  fi
  sleep 1
done
echo "  every key deleted after ${deleted_after:-more than 70} s"
[[ -n "$deleted_after" && "$deleted_after" -le 46 ]] || fail "not deleted within the retention"
stream_age="$(curl -s "http://127.0.0.1:$NATS_MONITOR_PORT/jsz?streams=true&config=true" | jq -r '.account_details[].stream_detail[] | select(.name == "LOCATIONS") | .config.max_age')"
echo "  the LOCATIONS stream keeps events for $((stream_age / 1000000000)) s"
[[ "$((stream_age / 1000000000))" -eq 45 ]] || fail "the stream outlives the retention"

echo
echo "3) the default is 1 hour (deleted by a sweep every minute) and 30 s for queries:"
(cd services/courier-location && go test -count=1 -run 'TestLoadConfigDefaultsMatchTheIssue|TestJanitorDeletesEarlyEnough' ./cmd/... ./internal/app/ | sed 's/^/  /')

echo
echo "4) the coordinates never appear in the logs (debug level):"
grep -c . "$work/log.json" | sed 's/^/  log lines: /'
if grep -E '40\.12345|3\.65432' "$work/log.json"; then fail "coordinates in the logs"; fi
echo "  ok: neither 40.12345 nor 3.65432 is in them"
