# Sourced by the ops gateway evidence scripts, from the repository root, after
# `set -a; source "${ENV_FILE:-.env.example}"; set +a` and scripts/lib/lite-prometheus.sh.
#
#   ops_start_lite                      make up, and wait until the gateway answers
#   ops_post <base> <op> <json body>    POST /v1/operations/<op>; prints "<status> <body>"
#   ops_call <base> <op> <caller> <purpose> <arguments json>
#                                       the same, building the body; prints "<status> <body>"
#   ops_field <json> <python expr on d> evaluate an expression on the parsed JSON (d)
#   mysql_as <user> <password> <sql>    run SQL in the lite MySQL as that account (stdout, stderr)
#   new_order <customer> <lat> <lng>    place an order of the lite orders service; prints its id
#   move_order <id> <state> [reason]    move it; fails unless the service says 200
#   seed_dispatch <order id> <courier> <other courier>
#                                       dispatch's own tables: an assigned order with two closed offers
#   forget_dispatch <order id>          delete what seed_dispatch wrote
#   local_gateway <port> <work dir> [VAR=value ...]
#                                       build once and run a gateway on the host against the lite MySQL,
#                                       with the two accounts, ready; sets $local_pid
#   audit_count                         rows in the audit log

OPS_BASE="http://127.0.0.1:${OPS_GATEWAY_PORT:-8085}"
ORDERS_BASE="http://127.0.0.1:${ORDERS_HTTP_PORT:-8080}"

ops_start_lite() {
  make --no-print-directory up >/dev/null
  for _ in $(seq 1 40); do curl -sf "$OPS_BASE/readyz" >/dev/null && return 0; sleep 2; done
  echo "  the ops gateway is not ready on $OPS_BASE"; return 1
}

ops_post() {
  curl -s -w '\n%{http_code}' -X POST "$1/v1/operations/$2" -H 'Content-Type: application/json' -d "$3" |
    python3 -I -c 'import sys; raw = sys.stdin.read(); body, _, status = raw.rpartition("\n"); print(status, body.strip())'
}

ops_call() {
  local body
  body=$(python3 -I -c 'import json, sys
c, p, a = sys.argv[1:4]
b = {"arguments": json.loads(a)}
if c: b["caller"] = c
if p: b["purpose"] = p
print(json.dumps(b))' "$3" "$4" "$5")
  ops_post "$1" "$2" "$body"
}

ops_field() { python3 -I -c 'import json, sys; d = json.loads(sys.argv[1]); print(eval(sys.argv[2]))' "$1" "$2"; }

mysql_as() {
  docker compose -f platform/lite/compose.yaml --env-file "${ENV_FILE:-.env.example}" exec -T mysql \
    mysql -N -u"$1" -p"$2" -e "$3" 2>&1 | grep -v 'Using a password on the command line' || true
}

mysql_root_q() { mysql_as root "$MYSQL_ROOT_PASSWORD" "$1"; }

new_order() {
  local body r
  body=$(python3 -I -c 'import json, sys
print(json.dumps({"shop_id": "shop-1", "customer_id": sys.argv[1], "city": "madrid",
  "pickup": {"lat": 40.4168, "lng": -3.7038}, "dropoff": {"lat": float(sys.argv[2]), "lng": float(sys.argv[3])}}))' "$1" "$2" "$3")
  r=$(curl -s -w '\n%{http_code}' -X POST "$ORDERS_BASE/v1/orders" -H "Idempotency-Key: ops-$RANDOM-$(date +%s%N)" -H 'Content-Type: application/json' -d "$body")
  [[ "${r##*$'\n'}" == 201 ]] || { echo "  placing an order failed: $r" >&2; return 1; }
  python3 -I -c 'import json, sys; print(json.loads(sys.argv[1])["id"])' "${r%$'\n'*}"
}

move_order() {
  local body status
  body=$(python3 -I -c 'import json, sys; print(json.dumps({"to": sys.argv[1], "reason": sys.argv[2]}))' "$2" "${3:-}")
  status=$(curl -s -o /dev/null -w '%{http_code}' -X POST "$ORDERS_BASE/v1/orders/$1/transitions" -H 'Content-Type: application/json' -d "$body")
  [[ "$status" == 200 ]] || { echo "  moving $1 to $2 -> $status" >&2; return 1; }
}

seed_dispatch() {
  mysql_root_q "
    INSERT INTO recadia_dispatch.dispatch_orders (id, city, pickup_lat, pickup_lng, accepted_at, state, courier_id, next_attempt_at, first_offer_at, first_offer_outcome)
      VALUES ('$1', 'madrid', 40.4168, -3.7038, UTC_TIMESTAMP(6), 'closed', '$2', UTC_TIMESTAMP(6), UTC_TIMESTAMP(6), 'within');
    INSERT INTO recadia_dispatch.offers (id, order_id, courier_id, status, created_at, expires_at)
      VALUES (UUID(), '$1', '$3', 'rejected', UTC_TIMESTAMP(6) - INTERVAL 2 MINUTE, UTC_TIMESTAMP(6) + INTERVAL 1 HOUR),
             (UUID(), '$1', '$2', 'accepted', UTC_TIMESTAMP(6) - INTERVAL 1 MINUTE, UTC_TIMESTAMP(6) + INTERVAL 1 HOUR);" >/dev/null
}

forget_dispatch() {
  mysql_root_q "DELETE FROM recadia_dispatch.offers WHERE order_id = '$1'; DELETE FROM recadia_dispatch.dispatch_orders WHERE id = '$1';" >/dev/null
}

audit_count() { mysql_root_q "SELECT COUNT(*) FROM recadia_ops.audit_log"; }

local_gateway() {
  local port="$1" work="$2"; shift 2
  [[ -x "$work/ops-gateway" ]] || (cd services/ops-gateway && GOWORK=off go build -o "$work/ops-gateway" ./cmd/ops-gateway)
  env OPS_READ_DSN="ops_reader:$OPS_READER_PASSWORD@tcp(127.0.0.1:$MYSQL_PORT)/" \
    OPS_AUDIT_DSN="ops_audit:$OPS_AUDIT_PASSWORD@tcp(127.0.0.1:$MYSQL_PORT)/recadia_ops" \
    OPS_MASK_KEY="$OPS_MASK_KEY" HTTP_ADDR="127.0.0.1:$port" DRAIN_DELAY=0s SHUTDOWN_TIMEOUT=5s \
    "$@" "$work/ops-gateway" >>"$work/log-$port.json" 2>&1 &
  local_pid=$!
  for _ in $(seq 1 50); do curl -sf "http://127.0.0.1:$port/readyz" >/dev/null && return 0; sleep 0.2; done
  echo "  the local gateway on $port did not become ready:"; tail -5 "$work/log-$port.json"; return 1
}
