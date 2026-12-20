# Sourced by the courier-location evidence scripts: runs the service against the lite
# Redis and NATS on 127.0.0.1:18082 (HTTP) and :19092 (gRPC).
#
#   cl_setup <work dir>         start the lite Redis and NATS, empty the service's keys, build the service and locsim
#   cl_start [VAR=value ...]    start the service (logs to <work dir>/log.json), sets $pid
#   cl_stop                     stop the service with SIGTERM and wait for it
#   cl_redis <args...>          run a command on the lite Redis
#   record <json>               POST /v1/positions, print "<status> <body>"
#   nearby <lat> <lng> <radius> POST /v1/couriers/nearby, print "<status> <body>"
#   couriers_in <body>          print the courier ids of a nearby response, in order, comma separated
#   iso_ago <seconds>           an RFC 3339 time that many seconds ago

CL_URL="http://127.0.0.1:18082"

cl_setup() {
  CL_WORK="$1"
  export GOWORK=off
  set -a; source "${ENV_FILE:-.env.example}"; set +a
  docker compose -f platform/lite/compose.yaml --env-file "${ENV_FILE:-.env.example}" \
    up -d --wait --wait-timeout 120 redis-cache nats >/dev/null
  # The service's three keys only; everything else on the shared lite Redis is left alone.
  cl_redis DEL '{courier-location}:geo' '{courier-location}:seen' '{courier-location}:recv' >/dev/null
  (cd services/courier-location && go build -o "$CL_WORK/svc" ./cmd/courier-location && go build -o "$CL_WORK/locsim" ./cmd/locsim)
}

cl_redis() {
  docker compose -f platform/lite/compose.yaml --env-file "${ENV_FILE:-.env.example}" exec -T redis-cache valkey-cli "$@"
}

cl_start() {
  env REDIS_ADDR="127.0.0.1:$REDIS_CACHE_PORT" NATS_URL="nats://127.0.0.1:$NATS_PORT" \
    HTTP_ADDR=127.0.0.1:18082 GRPC_ADDR=127.0.0.1:19092 DRAIN_DELAY=1s SHUTDOWN_TIMEOUT=10s \
    "$@" "$CL_WORK/svc" >>"$CL_WORK/log.json" 2>&1 &
  pid=$!
  for _ in $(seq 1 50); do curl -sf "$CL_URL/readyz" >/dev/null && return 0; sleep 0.2; done
  echo "courier-location did not become ready:"; tail -20 "$CL_WORK/log.json"
  return 1
}

cl_stop() {
  kill -TERM "$pid" 2>/dev/null || true
  wait "$pid" 2>/dev/null || true
}

# Prints "<status> <body>".
cl_http() {
  curl -s -w ' %{http_code}' "$@" | python3 -c '
import sys
raw = sys.stdin.read()
body, _, status = raw.rpartition(" ")
print(status, body.strip())'
}

record() { cl_http -X POST "$CL_URL/v1/positions" -H 'Content-Type: application/json' -d "$1"; }

nearby() {
  cl_http -X POST "$CL_URL/v1/couriers/nearby" -H 'Content-Type: application/json' \
    -d "{\"lat\":$1,\"lng\":$2,\"radius_m\":$3,\"limit\":100}"
}

status_of() { echo "${1%% *}"; }
body_of() { echo "${1#* }"; }

couriers_in() {
  python3 -c 'import json,sys; print(",".join(c["courier_id"] for c in json.loads(sys.argv[1])["couriers"]))' "$1"
}

iso_ago() {
  python3 -c 'import sys,datetime as d; print((d.datetime.now(d.timezone.utc)-d.timedelta(seconds=float(sys.argv[1]))).strftime("%Y-%m-%dT%H:%M:%S.%f")[:-3]+"Z")' "$1"
}

# position <courier> <lat> <lng> <recorded at>
position() { printf '{"courier_id":"%s","lat":%s,"lng":%s,"recorded_at":"%s"}' "$1" "$2" "$3" "$4"; }
batch() { printf '{"positions":[%s]}' "$(IFS=,; echo "$*")"; }
