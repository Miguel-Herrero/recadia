# shellcheck shell=bash
# Sourced by the courier-location evidence scripts: runs the service against the
# lite profile on 127.0.0.1:18082, with its Valkey keys emptied first.
#
#   location_setup <work dir>      start the lite profile, build the service, empty its keys
#   location_start [VAR=value ...] start the service (logs to <work dir>/log.json), sets $pid
#   location_stop                  stop it
#   report <courier> <lat> <lng> <at>   send one position, print "<status> <json>"
#   nearby <query string>          GET /v1/couriers/nearby?<query>, print "<status> <json>"
#   couriers <json>                the courier ids of a nearby answer, in order, space-separated
#   valkey <args...>               run valkey-cli in the lite profile's cache
LOCATION_URL="http://127.0.0.1:18082"

location_setup() {
  LOCATION_WORK="$1"
  export GOWORK=off
  make --no-print-directory up >/dev/null
  set -a
  # shellcheck source=/dev/null
  source "${ENV_FILE:-.env.example}"
  set +a
  (cd services/courier-location && go build -o "$LOCATION_WORK/svc" ./cmd/courier-location)
  valkey DEL '{courier-location}:geo' '{courier-location}:sent' '{courier-location}:received' >/dev/null
}

valkey() {
  docker compose -f platform/lite/compose.yaml --env-file "${ENV_FILE:-.env.example}" exec -T redis-cache valkey-cli "$@"
}

location_start() {
  env REDIS_CACHE_ADDR="127.0.0.1:$REDIS_CACHE_PORT" NATS_URL="nats://127.0.0.1:$NATS_PORT" \
    HTTP_ADDR=127.0.0.1:18082 DRAIN_DELAY=1s SHUTDOWN_TIMEOUT=10s \
    "$@" "$LOCATION_WORK/svc" >>"$LOCATION_WORK/log.json" 2>&1 &
  pid=$!
  for _ in $(seq 1 50); do curl -sf "$LOCATION_URL/readyz" >/dev/null && return 0; sleep 0.2; done
  echo "courier-location did not become ready:"; tail -20 "$LOCATION_WORK/log.json"
  return 1
}

location_stop() {
  kill -TERM "$pid" 2>/dev/null || true
  wait "$pid" 2>/dev/null || true
}

# Prints "<status> <body>".
http() {
  local out
  out="$(curl -s -w '\n%{http_code}' "$@")"
  echo "${out##*$'\n'} ${out%$'\n'*}"
}

report() {
  http -X POST "$LOCATION_URL/v1/positions" -H 'Content-Type: application/json' \
    -d "{\"positions\":[{\"courier_id\":\"$1\",\"lat\":$2,\"lng\":$3,\"at\":\"$4\"}]}"
}

nearby() { http "$LOCATION_URL/v1/couriers/nearby?$1"; }

couriers() { jq -r '[.couriers[].courier_id] | join(" ")' <<<"$1"; }

now_utc() { ago 0; }
ago() { python3 -c "import datetime,sys;print((datetime.datetime.now(datetime.timezone.utc)-datetime.timedelta(seconds=int(sys.argv[1]))).strftime('%Y-%m-%dT%H:%M:%S.%fZ'))" "$1"; }
