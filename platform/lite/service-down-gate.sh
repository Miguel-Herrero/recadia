#!/usr/bin/env bash
# Keeps ServiceDown quiet while `make up` is still starting the services, and turns it on after.
#
# The monitoring stack starts first and the services minutes later (migrations, image builds), so
# a rule that looks for "no metrics for 3 minutes" fires for every service during a normal start.
# The lite Prometheus sees platform/alerts/rules/service-down.rules.yml through a file in
# platform/lite/.state that this script controls (compose.yaml mounts it over the real one):
#
#   disarm  before the stack starts: the file holds no rules. Does nothing when the monitoring
#           stack is already running, so a second `make up` never silences a running alert.
#   arm     after the services were started (or failed to): wait until every expected service has
#           sent metrics, then put the rule in place and make Prometheus load it. A service that
#           never reports within the wait is not waited for any longer: the alert fires for it.
#
# The file is written in place, never replaced, because a bind-mounted file is tied to its inode.
set -euo pipefail
root="$(cd "$(dirname "$0")/../.." && pwd)"
rule="$root/platform/alerts/rules/service-down.rules.yml"
state="$root/platform/lite/.state"
gate="$state/service-down.rules.yml"
compose=(docker compose -f "$root/platform/lite/compose.yaml" --env-file "${ENV_FILE:-$root/.env.example}")
wait_seconds="${SERVICE_DOWN_GATE_WAIT:-90}"

prom() { "${compose[@]}" exec -T lgtm curl -sf "$@"; }

# The jobs of the expected list, read from the rule file itself.
expected_jobs() { sed -nE 's/.*labels: \{job: ([a-z0-9-]+),.*/\1/p' "$rule"; }

reporting_jobs() {
  prom -G --data-urlencode 'query=count by (job) (target_info)' http://127.0.0.1:9090/api/v1/query |
    python3 -c 'import json,sys; [print(r["metric"].get("job","")) for r in json.load(sys.stdin)["data"]["result"]]'
}

rule_loaded() {
  prom http://127.0.0.1:9090/api/v1/rules | grep -q '"name":"ServiceDown"'
}

# Makes Prometheus read its rule files again without a restart: the reload endpoint when the
# lifecycle API is on, otherwise SIGHUP to the prometheus process (the same reload, no flag needed).
reload() {
  if prom -X POST http://127.0.0.1:9090/-/reload >/dev/null 2>&1; then
    echo "service-down-gate: reloaded through the HTTP endpoint"
    return 0
  fi
  "${compose[@]}" exec -T lgtm sh -c '
    found=1
    for p in /proc/[0-9]*; do
      case "$(readlink "$p/exe" 2>/dev/null)" in
        */prometheus) kill -HUP "${p#/proc/}" && found=0 ;;
      esac
    done
    exit $found' && echo "service-down-gate: reloaded with SIGHUP"
}

mkdir -p "$state"
case "${1:-}" in
  disarm)
    if [[ -n "$("${compose[@]}" ps --status running --services 2>/dev/null | grep -x lgtm || true)" && -s "$gate" ]]; then
      echo "service-down-gate: monitoring is already running, left as it is"
      exit 0
    fi
    printf 'groups: []\n' >"$gate"
    echo "service-down-gate: ServiceDown is off until the services are up"
    ;;
  arm)
    echo "service-down-gate: waiting for the services to report (up to ${wait_seconds}s)"
    start=$SECONDS
    missing="$(expected_jobs)"
    while (( SECONDS - start < wait_seconds )); do
      have="$(reporting_jobs 2>/dev/null || true)"
      missing="$(comm -23 <(expected_jobs | sort) <(sort <<<"$have"))"
      [[ -z "$missing" ]] && break
      sleep 3
    done
    if [[ -n "$missing" ]]; then
      echo "service-down-gate: no metrics yet from: $(tr '\n' ' ' <<<"$missing")(ServiceDown will report them)"
    fi
    cat "$rule" >"$gate"
    if ! reload; then
      echo "service-down-gate: Prometheus could not be told to reload, restarting the monitoring container"
      "${compose[@]}" restart lgtm >/dev/null
      "${compose[@]}" up -d --wait --wait-timeout 120 lgtm >/dev/null
    fi
    # The reload is asynchronous, and a file mount can take a moment to show the change.
    for _ in $(seq 1 20); do
      rule_loaded && { echo "service-down-gate: ServiceDown is on"; exit 0; }
      sleep 2
    done
    echo "service-down-gate: Prometheus did not load ServiceDown"
    exit 1
    ;;
  *)
    echo "usage: service-down-gate.sh disarm|arm" >&2
    exit 2
    ;;
esac
