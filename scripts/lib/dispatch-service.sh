# Sourced by the dispatch evidence scripts. Runs a small city against the lite infrastructure
# (MySQL, NATS, the cache Redis, Grafana's Prometheus): the orders service on 127.0.0.1:18081,
# courier-location on :18082 and dispatch on :18083 (a second replica on :18084), each on
# throwaway databases, and the simulator that judges them from outside (services/dispatch/cmd/dispsim).
#
#   dsp_setup <work dir>          start the infrastructure, stop the lite dispatch, migrate, build everything
#   dsp_start_all [VAR=value ...] start orders, courier-location and dispatch replica 1 (variables go to dispatch)
#   dsp_start_replica <n> [VAR=value ...]   start dispatch replica n (1 or 2): 1808(2+n), gRPC 1909(2+n)
#   dsp_sim <args...>             run the simulator against them
#   dsp_stop_all                  stop what was started and remove the consumer created on the ORDERS stream
#   dsp_sql <sql>                 run a query on dispatch's database, print rows without headers

DSP_ORDERS_URL="http://127.0.0.1:18081"
DSP_LOCATION_URL="http://127.0.0.1:18082"
DSP_DB=dispatch_evidence
DSP_ORDERS_DB=dispatch_evidence_orders
DSP_PIDS=()

dsp_compose() { docker compose -f platform/lite/compose.yaml --env-file "${ENV_FILE:-.env.example}" "$@"; }

dsp_mysql() { dsp_compose exec -T mysql mysql -uroot -p"$MYSQL_ROOT_PASSWORD" "$@" 2>/dev/null; }

dsp_sql() { dsp_mysql -N "$DSP_DB" -e "$1"; }

dsp_setup() {
  DSP_WORK="$1"
  export GOWORK=off ATLAS_NO_UPDATE_NOTIFIER=1
  set -a; source "${ENV_FILE:-.env.example}"; set +a
  make --no-print-directory "$PWD/bin/atlas-v1.4.0" >/dev/null
  dsp_compose up -d --wait --wait-timeout 300 mysql redis-cache nats lgtm >/dev/null
  # A dispatch already running in the lite profile would answer for the same orders and couriers.
  dsp_compose --profile services stop dispatch >/dev/null 2>&1 || true
  DSP_CONSUMER="dispatch-evidence-$$-$RANDOM"

  dsp_mysql -e "DROP DATABASE IF EXISTS $DSP_DB; CREATE DATABASE $DSP_DB; DROP DATABASE IF EXISTS $DSP_ORDERS_DB; CREATE DATABASE $DSP_ORDERS_DB;"
  bin/atlas-v1.4.0 migrate apply --dir file://services/dispatch/migrations \
    --url "mysql://root:$MYSQL_ROOT_PASSWORD@127.0.0.1:$MYSQL_PORT/$DSP_DB" >/dev/null
  bin/atlas-v1.4.0 migrate apply --dir file://services/orders/migrations \
    --url "mysql://root:$MYSQL_ROOT_PASSWORD@127.0.0.1:$MYSQL_PORT/$DSP_ORDERS_DB" >/dev/null
  # Positions of earlier runs: the service's three keys only.
  dsp_compose exec -T redis-cache valkey-cli DEL '{courier-location}:geo' '{courier-location}:seen' '{courier-location}:recv' >/dev/null

  (cd services/orders && go build -o "$DSP_WORK/orders" ./cmd/orders)
  (cd services/courier-location && go build -o "$DSP_WORK/location" ./cmd/courier-location)
  (cd services/dispatch && go build -o "$DSP_WORK/dispatch" ./cmd/dispatch && go build -o "$DSP_WORK/dispsim" ./cmd/dispsim)
}

# dsp_launch <name> <binary> <ready url> [VAR=value ...]
dsp_launch() {
  local name="$1" bin="$2" ready="$3"; shift 3
  env "$@" "$bin" >>"$DSP_WORK/$name.log" 2>&1 &
  DSP_PIDS+=($!)
  for _ in $(seq 1 100); do curl -sf "$ready" >/dev/null && return 0; sleep 0.2; done
  echo "$name did not become ready:"; tail -20 "$DSP_WORK/$name.log"
  return 1
}

dsp_start_replica() {
  local n="$1"; shift
  dsp_launch "dispatch$n" "$DSP_WORK/dispatch" "http://127.0.0.1:1808$((2 + n))/readyz" \
    MYSQL_DSN="root:$MYSQL_ROOT_PASSWORD@tcp(127.0.0.1:$MYSQL_PORT)/$DSP_DB" NATS_URL="nats://127.0.0.1:$NATS_PORT" \
    COURIER_LOCATION_URL="$DSP_LOCATION_URL" ORDERS_CONSUMER="$DSP_CONSUMER" ORDERS_NEW_ONLY=true \
    OTEL_EXPORTER_OTLP_ENDPOINT="http://127.0.0.1:$OTLP_GRPC_PORT" OTEL_EXPORTER_OTLP_INSECURE=true OTEL_METRIC_EXPORT_INTERVAL=2000 \
    HTTP_ADDR="127.0.0.1:1808$((2 + n))" GRPC_ADDR="127.0.0.1:1909$((2 + n))" DRAIN_DELAY=1s SHUTDOWN_TIMEOUT=10s "$@"
}

dsp_start_all() {
  dsp_launch orders "$DSP_WORK/orders" "$DSP_ORDERS_URL/readyz" \
    MYSQL_DSN="root:$MYSQL_ROOT_PASSWORD@tcp(127.0.0.1:$MYSQL_PORT)/$DSP_ORDERS_DB" NATS_URL="nats://127.0.0.1:$NATS_PORT" \
    HTTP_ADDR=127.0.0.1:18081 GRPC_ADDR=127.0.0.1:19091 DRAIN_DELAY=1s SHUTDOWN_TIMEOUT=10s
  dsp_launch courier-location "$DSP_WORK/location" "$DSP_LOCATION_URL/readyz" \
    REDIS_ADDR="127.0.0.1:$REDIS_CACHE_PORT" NATS_URL="nats://127.0.0.1:$NATS_PORT" \
    HTTP_ADDR=127.0.0.1:18082 GRPC_ADDR=127.0.0.1:19092 DRAIN_DELAY=1s SHUTDOWN_TIMEOUT=10s
  dsp_start_replica 1 "$@"
}

dsp_sim() {
  "$DSP_WORK/dispsim" -nats "nats://127.0.0.1:$NATS_PORT" -orders "$DSP_ORDERS_URL" -location "$DSP_LOCATION_URL" "$@"
}

dsp_stop_all() {
  local p
  for p in ${DSP_PIDS[@]+"${DSP_PIDS[@]}"}; do kill -TERM "$p" 2>/dev/null || true; done
  for p in ${DSP_PIDS[@]+"${DSP_PIDS[@]}"}; do wait "$p" 2>/dev/null || true; done
  DSP_PIDS=()
  if [[ -x "${DSP_WORK:-}/dispsim" && -n "${DSP_CONSUMER:-}" ]]; then
    dsp_sim -scenario cleanup -consumer "$DSP_CONSUMER" >/dev/null 2>&1 || true
  fi
}
