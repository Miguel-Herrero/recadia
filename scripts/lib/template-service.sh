# Sourced by evidence scripts: runs the service template against the lite
# profile. start_template <database> <work dir> starts it on 127.0.0.1:18080
# (HTTP) and :19090 (gRPC), logging to <work dir>/log.json, and sets $pid.
# Extra environment for the service can be passed in TEMPLATE_ENV (array).

start_template() {
  local db="$1" work="$2"
  export GOWORK=off ATLAS_NO_UPDATE_NOTIFIER=1
  make --no-print-directory up >/dev/null
  make --no-print-directory "$PWD/bin/atlas-v1.4.0" >/dev/null
  set -a; source "${ENV_FILE:-.env.example}"; set +a

  docker compose -f platform/lite/compose.yaml --env-file "${ENV_FILE:-.env.example}" exec -T mysql \
    mysql -uroot -p"$MYSQL_ROOT_PASSWORD" -e "DROP DATABASE IF EXISTS $db; CREATE DATABASE $db;" 2>/dev/null
  bin/atlas-v1.4.0 migrate apply --dir file://platform/template/service/migrations \
    --url "mysql://root:$MYSQL_ROOT_PASSWORD@127.0.0.1:$MYSQL_PORT/$db"

  (cd platform/template/service && go build -o "$work/svc" ./cmd/template)
  env MYSQL_DSN="root:$MYSQL_ROOT_PASSWORD@tcp(127.0.0.1:$MYSQL_PORT)/$db" \
    REDIS_QUEUE_ADDR="127.0.0.1:$REDIS_QUEUE_PORT" NATS_URL="nats://127.0.0.1:$NATS_PORT" \
    OTEL_EXPORTER_OTLP_ENDPOINT="http://127.0.0.1:$OTLP_GRPC_PORT" OTEL_EXPORTER_OTLP_INSECURE=true \
    HTTP_ADDR=127.0.0.1:18080 GRPC_ADDR=127.0.0.1:19090 DRAIN_DELAY=2s SHUTDOWN_TIMEOUT=10s \
    ${TEMPLATE_ENV[@]+"${TEMPLATE_ENV[@]}"} "$work/svc" >"$work/log.json" 2>&1 &
  pid=$!
  for _ in $(seq 1 50); do curl -sf http://127.0.0.1:18080/readyz >/dev/null && return 0; sleep 0.2; done
  echo "the template did not become ready:"; tail -20 "$work/log.json"
  return 1
}
