# Sourced by the lite evidence scripts: ask the lite Prometheus (inside the lgtm container).
#
#   lite_compose <args...>      docker compose on the lite profile, services included
#   prom_get <path-and-query>   GET against Prometheus, prints the body
#   prom_query <promql>         instant query, prints the number of series returned
#   alert_state <name> [<json>] prints "firing", "pending" or "inactive"; with a JSON object of
#                               labels, only alerts carrying all of them count

lite_compose() {
  docker compose -f platform/lite/compose.yaml --env-file "${ENV_FILE:-.env.example}" --profile services "$@"
}

prom_get() {
  lite_compose exec -T lgtm curl -sfG "http://127.0.0.1:9090$1"
}

prom_query() {
  lite_compose exec -T lgtm curl -sfG --data-urlencode "query=$1" http://127.0.0.1:9090/api/v1/query |
    python3 -c 'import json,sys; print(len(json.load(sys.stdin)["data"]["result"]))'
}

# require_quiet_dispatch fails when dispatch still works on orders: they would compete with the
# run for couriers and make its first-offer times mean nothing. `make reset` starts clean.
require_quiet_dispatch() {
  local busy
  # A stack that is not running has nothing in flight (CI brings it up after this check).
  if ! lite_compose ps --status running --services 2>/dev/null | grep -qx mysql; then
    echo "  the lite profile is not running: nothing in flight"
    return 0
  fi
  busy=$(lite_compose exec -T mysql sh -c 'mysql -uroot -p"$MYSQL_ROOT_PASSWORD" recadia_dispatch -N \
    -e "SELECT COUNT(*) FROM dispatch_orders WHERE state IN (\"waiting\",\"offered\",\"assigned\")"' 2>/dev/null)
  if [[ "${busy:-x}" != 0 ]]; then
    echo "  dispatch still holds ${busy:-an unknown number of} open orders from earlier runs; run make reset first" >&2
    return 1
  fi
}

alert_state() {
  prom_get /api/v1/alerts | python3 -c '
import json, sys
name = sys.argv[1]
want = json.loads(sys.argv[2]) if sys.argv[2] else {}
states = [a["state"] for a in json.load(sys.stdin)["data"]["alerts"]
          if a["labels"].get("alertname") == name and all(a["labels"].get(k) == v for k, v in want.items())]
print("firing" if "firing" in states else "pending" if "pending" in states else "inactive")' "$1" "${2:-}"
}
