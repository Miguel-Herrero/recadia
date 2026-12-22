#!/usr/bin/env bash
# AC: a fresh make up produces no ServiceDown alert and no alert email for any service; a service that never starts during make up still fires ServiceDown, and a service stopped after start-up fires within the current time limit.
set -euo pipefail
source scripts/lib/lite-prometheus.sh
blocker=""
# Whatever happens, the port blocker goes away and the stack is deleted, so the next evidence starts clean.
cleanup() {
  if [[ -n "$blocker" ]]; then
    kill "$blocker" 2>/dev/null || true
    wait "$blocker" 2>/dev/null || true
  fi
  make --no-print-directory reset >/dev/null 2>&1 || true
}
trap cleanup EXIT

wait_for() { # <description> <timeout seconds> <command...>
  local what="$1" limit="$2"; shift 2
  local start=$SECONDS
  until "$@"; do
    (( SECONDS - start < limit )) || { echo "  timed out after ${limit}s: $what"; return 1; }
    sleep 5
  done
  echo "  $what (after $((SECONDS - start))s)"
}

# What Prometheus sees, printed on every outcome so the CI log explains a failure.
show() {
  echo "  alerts (state, job, activeAt):"
  prom_get /api/v1/alerts | python3 -c '
import json, sys
alerts = [a for a in json.load(sys.stdin)["data"]["alerts"] if a["labels"].get("alertname") == "ServiceDown"]
for a in sorted(alerts, key=lambda a: a["labels"].get("job", "")):
    print("    %-8s %-18s %s" % (a["state"], a["labels"].get("job", "?"), a.get("activeAt")))
if not alerts:
    print("    (none)")'
  echo "  jobs Prometheus has target_info for:"
  prom_get '/api/v1/query?query=count+by+(job)+(target_info)' | python3 -c '
import json, sys
rows = json.load(sys.stdin)["data"]["result"]
for r in sorted(rows, key=lambda r: r["metric"].get("job", "")):
    print("    %-18s %s" % (r["metric"].get("job", "?"), r["value"][1]))
if not rows:
    print("    (none)")'
}
history() { prom_query 'count_over_time(ALERTS{alertname="ServiceDown"}[2h])'; }
mails() {
  curl -sf "http://127.0.0.1:${MAILPIT_UI_PORT:-8025}/api/v1/search?query=ServiceDown" |
    python3 -c 'import json,sys; print(json.load(sys.stdin)["messages_count"])'
}
firing_jobs() {
  prom_get /api/v1/alerts | python3 -c '
import json, sys
print(" ".join(sorted(a["labels"].get("job", "?") for a in json.load(sys.stdin)["data"]["alerts"]
    if a["labels"].get("alertname") == "ServiceDown" and a["state"] == "firing")))'
}
city_view_firing() { [[ " $(firing_jobs) " == *" city-view "* ]]; }
orders_firing() { [[ " $(firing_jobs) " == *" orders "* ]]; }
orders_quiet() { [[ " $(firing_jobs) " != *" orders "* ]]; }

echo "1) a fresh make up (data deleted first) sends no ServiceDown and no email:"
make --no-print-directory reset >/dev/null 2>&1
start=$SECONDS
make --no-print-directory up
echo "  make up took $((SECONDS - start))s"
# The rule is on after make up: the alert must be known, and a few evaluations (15s each) must pass.
prom_get /api/v1/rules | grep -q '"name":"ServiceDown"' || { echo "  FAILED: ServiceDown is not loaded after make up"; exit 1; }
echo "  ServiceDown is loaded; waiting 75s for evaluations and for any email to arrive"
sleep 75
show
echo "  ServiceDown series in the alert history since the stack was created: $(history)"
echo "  emails mentioning ServiceDown in Mailpit: $(mails)"
[[ $(history) -eq 0 ]] || { echo "  FAILED: ServiceDown was pending or firing at some point of the start"; exit 1; }
[[ $(mails) -eq 0 ]] || { echo "  FAILED: an email mentions ServiceDown"; exit 1; }
echo "  quiet: no alert, no email"
# Every service of the rule's expected list (ops-gateway included, idle most of the time) must be
# sending target_info, otherwise "quiet" could just mean the rule never saw it.
expected="$(sed -nE 's/.*labels: \{job: ([a-z0-9-]+),.*/\1/p' platform/alerts/rules/service-down.rules.yml | sort)"
reporting="$(prom_get '/api/v1/query?query=count+by+(job)+(target_info)' | python3 -c '
import json, sys
for r in json.load(sys.stdin)["data"]["result"]:
    print(r["metric"].get("job", ""))' | sort)"
silent="$(comm -23 <(echo "$expected") <(echo "$reporting") | tr '\n' ' ')"
[[ -z "$silent" ]] || { echo "  FAILED: no target_info from: $silent"; exit 1; }
echo "  every expected service sends target_info: $(echo $expected)"

echo
echo "2) a service stopped after start-up fires within the current limit (3 minutes of silence plus evaluation):"
lite_compose stop orders >/dev/null
wait_for "ServiceDown fires for orders" 330 orders_firing || { show; exit 1; }
show
lite_compose start orders >/dev/null
wait_for "ServiceDown for orders resolves" 330 orders_quiet

echo
echo "3) a service that never starts during make up still fires (city-view cannot bind its port):"
make --no-print-directory reset >/dev/null 2>&1
# make up sources the env file, which replaces any CITY_VIEW_HTTP_PORT given here, so the port to
# take is the one the env file names.
port="$(set -a; source "${ENV_FILE:-.env.example}"; echo "${CITY_VIEW_HTTP_PORT:-8084}")"
echo "  holding 127.0.0.1:$port"
python3 -c '
import socket, sys, time
s = socket.socket(); s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
s.bind(("127.0.0.1", int(sys.argv[1]))); s.listen(); time.sleep(3600)' "$port" &
blocker=$!
sleep 1
if make --no-print-directory up; then
  echo "  FAILED: make up succeeded although city-view could not start"; exit 1
fi
echo "  make up failed, as it should; container states (docker compose ps -a):"
lite_compose ps -a --format 'table {{.Service}}\t{{.State}}\t{{.Status}}' | sed 's/^/    /'
wait_for "ServiceDown fires for city-view" 330 city_view_firing || { show; exit 1; }
show
# docker compose stops starting services once one fails, so others (city-sim, say) may never have
# started, and the alert for those is true. It must never fire for a service that is running.
running="$(lite_compose ps --status running --services | sort)"
echo "  running services: $(echo $running)"
wrong=""
for job in $(firing_jobs); do
  if grep -qx "$job" <<<"$running"; then wrong="$wrong $job"; fi
done
[[ -z "$wrong" ]] || { echo "  FAILED: ServiceDown fires for running services:$wrong"; exit 1; }
echo "  ServiceDown fires for city-view and only for services that are not running: $(echo $(firing_jobs))"
