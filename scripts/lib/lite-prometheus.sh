# Sourced by the lite evidence scripts: ask the lite Prometheus (inside the lgtm container).
#
#   lite_compose <args...>      docker compose on the lite profile, services included
#   prom_get <path-and-query>   GET against Prometheus, prints the body
#   prom_query <promql>         instant query, prints the number of series returned
#   alert_state <name>          prints "firing", "pending" or "inactive"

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

alert_state() {
  prom_get /api/v1/alerts | python3 -c '
import json, sys
name = sys.argv[1]
states = [a["state"] for a in json.load(sys.stdin)["data"]["alerts"] if a["labels"].get("alertname") == name]
print("firing" if "firing" in states else "pending" if "pending" in states else "inactive")' "$1"
}
