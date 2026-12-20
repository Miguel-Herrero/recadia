#!/usr/bin/env bash
# AC: stopping orders makes the ServiceDown alert fire in the lite Prometheus, and starting it again resolves it.
set -euo pipefail
source scripts/lib/lite-prometheus.sh
trap 'lite_compose start orders >/dev/null 2>&1 || true' EXIT

wait_for() { # <description> <timeout seconds> <command...>
  local what="$1" limit="$2"; shift 2
  local start=$SECONDS
  until "$@"; do
    (( SECONDS - start < limit )) || { echo "  timed out after ${limit}s: $what"; return 1; }
    sleep 5
  done
  echo "  $what (after $((SECONDS - start))s)"
}
reporting() { [[ $(prom_query 'target_info{job="orders"}') -ge 1 ]]; }
is_firing() { [[ $(alert_state ServiceDown) == firing ]]; }
is_inactive() { [[ $(alert_state ServiceDown) == inactive ]]; }

echo "1) with orders running, the alert is quiet:"
make --no-print-directory up >/dev/null
wait_for "orders reports to Prometheus" 120 reporting
is_inactive
echo "  ServiceDown: inactive"

echo
echo "2) stopping orders makes ServiceDown fire (3 minute window plus evaluation):"
lite_compose stop orders >/dev/null
wait_for "ServiceDown is firing" 420 is_firing
prom_get /api/v1/alerts | python3 -c '
import json, sys
for a in json.load(sys.stdin)["data"]["alerts"]:
    if a["labels"]["alertname"] == "ServiceDown":
        print("  labels:", a["labels"]); print("  summary:", a["annotations"]["summary"])'

echo
echo "3) starting it again resolves it:"
lite_compose start orders >/dev/null
wait_for "ServiceDown is resolved" 420 is_inactive
