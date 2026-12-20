# Sourced by the orders evidence scripts: runs the orders service against the
# lite profile on 127.0.0.1:18081 (HTTP) and :19091 (gRPC).
#
#   orders_setup <database> <work dir>   start the lite profile, create an empty database, build the service
#   orders_start [VAR=value ...]         start the service (logs to <work dir>/log.json), sets $pid
#   orders_kill                          SIGKILL the service: no shutdown, no flush
#   mysql_query <sql>                    run a query, print its rows without headers
#   place <idempotency key>              place an order, print "<status> <json>"
#   transition <id> <state> [reason]     move an order, print "<status> <json>"
#   field <json> <name>                  print one top-level field of a JSON document
#   stream_messages                      number of messages in the ORDERS stream, read from NATS

ORDERS_URL="http://127.0.0.1:18081"
ORDERS_BODY='{"shop_id":"shop-1","customer_id":"customer-1","city":"madrid","pickup":{"lat":40.4168,"lng":-3.7038},"dropoff":{"lat":40.4300,"lng":-3.6800}}'

orders_setup() {
  ORDERS_DB="$1"; ORDERS_WORK="$2"
  export GOWORK=off ATLAS_NO_UPDATE_NOTIFIER=1
  make --no-print-directory up >/dev/null
  make --no-print-directory "$PWD/bin/atlas-v1.4.0" >/dev/null
  set -a; source "${ENV_FILE:-.env.example}"; set +a

  mysql_root -e "DROP DATABASE IF EXISTS $ORDERS_DB; CREATE DATABASE $ORDERS_DB;"
  bin/atlas-v1.4.0 migrate apply --dir file://services/orders/migrations \
    --url "mysql://root:$MYSQL_ROOT_PASSWORD@127.0.0.1:$MYSQL_PORT/$ORDERS_DB" >/dev/null
  (cd services/orders && go build -o "$ORDERS_WORK/svc" ./cmd/orders)
}

mysql_root() {
  docker compose -f platform/lite/compose.yaml --env-file "${ENV_FILE:-.env.example}" exec -T mysql \
    mysql -uroot -p"$MYSQL_ROOT_PASSWORD" "$@" 2>/dev/null
}

mysql_query() { mysql_root -N "$ORDERS_DB" -e "$1"; }

orders_start() {
  env MYSQL_DSN="root:$MYSQL_ROOT_PASSWORD@tcp(127.0.0.1:$MYSQL_PORT)/$ORDERS_DB" \
    NATS_URL="nats://127.0.0.1:$NATS_PORT" \
    OTEL_EXPORTER_OTLP_ENDPOINT="http://127.0.0.1:$OTLP_GRPC_PORT" OTEL_EXPORTER_OTLP_INSECURE=true \
    HTTP_ADDR=127.0.0.1:18081 GRPC_ADDR=127.0.0.1:19091 DRAIN_DELAY=1s SHUTDOWN_TIMEOUT=10s \
    "$@" "$ORDERS_WORK/svc" >>"$ORDERS_WORK/log.json" 2>&1 &
  pid=$!
  for _ in $(seq 1 50); do curl -sf "$ORDERS_URL/readyz" >/dev/null && return 0; sleep 0.2; done
  echo "orders did not become ready:"; tail -20 "$ORDERS_WORK/log.json"
  return 1
}

orders_kill() {
  kill -KILL "$pid" 2>/dev/null || true
  wait "$pid" 2>/dev/null || true
}

# Prints "<status> <body>".
http() {
  curl -s -w ' %{http_code}' "$@" | python3 -c '
import sys
raw = sys.stdin.read()
body, _, status = raw.rpartition(" ")
print(status, body.strip())'
}

place() {
  http -X POST "$ORDERS_URL/v1/orders" -H "Idempotency-Key: $1" -H 'Content-Type: application/json' -d "$ORDERS_BODY"
}

transition() {
  local reason="${3:-}"
  http -X POST "$ORDERS_URL/v1/orders/$1/transitions" -H 'Content-Type: application/json' \
    -d "$(python3 -c 'import json,sys; print(json.dumps({"to": sys.argv[1], "reason": sys.argv[2]}))' "$2" "$reason")"
}

status_of() { echo "${1%% *}"; }
json_of() { echo "${1#* }"; }

field() { python3 -c 'import json,sys; print(json.loads(sys.argv[1]).get(sys.argv[2], ""))' "$1" "$2"; }

# Places an order and moves it through the states in order. Prints its id.
order_in_state() {
  local key="$1" target="$2" id r
  r=$(place "$key"); id=$(field "$(json_of "$r")" id)
  if [[ "$target" == cancelled ]]; then
    transition "$id" cancelled "evidence" >/dev/null
  elif [[ "$target" != placed ]]; then
    for s in accepted preparing picked_up delivered; do
      transition "$id" "$s" >/dev/null
      [[ "$s" == "$target" ]] && break
    done
  fi
  echo "$id"
}

stream_messages() {
  curl -sf "http://127.0.0.1:$NATS_MONITOR_PORT/jsz?streams=true" | python3 -c '
import json, sys
data = json.load(sys.stdin)
for account in data.get("account_details", []):
    for stream in account.get("stream_detail", []):
        if stream["name"] == "ORDERS":
            print(stream["state"]["messages"]); sys.exit(0)
print(0)'
}
