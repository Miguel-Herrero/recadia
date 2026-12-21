#!/usr/bin/env bash
# Starts or stops a seeded incident in the lite profile and writes its ground truth.
# Usage: scripts/incident.sh start|stop <name>     scripts/incident.sh list
#
# Incidents are the files in platform/incidents/. Each ground truth is one JSON file (incident,
# cause, start and stop time, expected alert) in INCIDENT_TRUTH_DIR, default ~/.recadia/incident-truth.
# That directory must be outside this checkout: agents work inside a worktree of it and must not
# be able to read the answer of the investigation they are asked to do.
set -euo pipefail
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)"
cd "$root"
source scripts/lib/lite-prometheus.sh

cmd="${1:-}"
name="${2:-}"
defs=platform/incidents

die() { echo "incident: $*" >&2; exit 1; }
now() { date -u +%Y-%m-%dT%H:%M:%SZ; }

if [[ "$cmd" == list ]]; then
  for f in "$defs"/*.sh; do basename "$f" .sh; done
  exit 0
fi
[[ "$cmd" == start || "$cmd" == stop ]] || { echo "usage: scripts/incident.sh start|stop <name> | list" >&2; exit 2; }
[[ "$name" =~ ^[a-z][a-z0-9-]{1,40}$ && -f "$defs/$name.sh" ]] ||
  { echo "usage: make incident NAME=<name>; incidents: $("$0" list | tr '\n' ' ')" >&2; exit 2; }

# The ground truth goes outside the checkout (and any worktree of it), as an absolute path.
truth="${INCIDENT_TRUTH_DIR:-$HOME/.recadia/incident-truth}"
mkdir -p "$truth"
truth="$(cd "$truth" && pwd -P)"
common="$(cd "$(git rev-parse --git-common-dir)/.." && pwd -P)"
for inside in "$root" "$common"; do
  case "$truth/" in "$inside"/*) die "INCIDENT_TRUTH_DIR ($truth) is inside the checkout $inside: agents could read it" ;; esac
done
active="$truth/$name.active"

# shellcheck disable=SC1090
set -a; source "${ENV_FILE:-.env.example}"; set +a
orders_url="http://127.0.0.1:${ORDERS_HTTP_PORT:-8080}"

# --- helpers for the definitions -------------------------------------------------------------
incident_compose() { lite_compose "$@"; }

incident_wait_healthy() { # <service>
  for _ in $(seq 1 60); do
    [[ "$(incident_compose ps --format '{{.Health}}' "$1")" == healthy ]] && return 0
    sleep 2
  done
  die "$1 did not become healthy"
}

json_field() { python3 -I -c 'import json,sys; print(json.load(sys.stdin)[sys.argv[1]])' "$1"; }

# incident_place_order <label> <city> [accepted]: places an order and sets INCIDENT_DETAIL to its id.
incident_place_order() {
  local label="$1" city="$2" and_accept="${3:-}" out id body
  body="{\"shop_id\":\"incident-shop\",\"customer_id\":\"incident-customer\",\"city\":\"$city\",\"pickup\":{\"lat\":40.4168,\"lng\":-3.7038},\"dropoff\":{\"lat\":40.4300,\"lng\":-3.6800}}"
  for _ in 1 2 3 4 5; do
    out="$(curl -sf --max-time 10 -X POST "$orders_url/v1/orders" -H "Idempotency-Key: incident-$label-$$-$RANDOM" \
      -H 'Content-Type: application/json' -d "$body")" && break
    out=""; sleep 3
  done
  [[ -n "$out" ]] || die "orders did not accept the order at $orders_url (is the lite profile up? make up)"
  id="$(json_field id <<<"$out")"
  INCIDENT_DETAIL="$id"
  if [[ "$and_accept" == accepted ]]; then
    curl -sf --max-time 10 -X POST "$orders_url/v1/orders/$id/transitions" -H 'Content-Type: application/json' \
      -d '{"to":"accepted"}' >/dev/null || die "order $id could not be accepted"
  fi
}

# incident_cancel_order <id>: cancels the order of the incident; an order already cancelled is fine.
incident_cancel_order() {
  [[ -n "${1:-}" ]] || return 0
  local code
  code="$(curl -s --max-time 10 -o /dev/null -w '%{http_code}' -X POST "$orders_url/v1/orders/$1/transitions" \
    -H 'Content-Type: application/json' -d '{"to":"cancelled","reason":"seeded incident ended"}')"
  [[ "$code" == 200 || "$code" == 409 ]] || die "order $1 could not be cancelled (HTTP $code)"
}

# --- the commands ----------------------------------------------------------------------------
# shellcheck disable=SC1090
source "$defs/$name.sh"
export INCIDENT_SECTION INCIDENT_CATALOG_ROW INCIDENT_CAUSE INCIDENT_ALERT INCIDENT_ALERT_LABELS INCIDENT_FIRES_WITHIN INCIDENT_RESOLVES_WITHIN

if [[ "$cmd" == start ]]; then
  [[ ! -e "$active" ]] || die "$name is already running (started $(json_field started_at <"$active")); make incident-stop NAME=$name"
  INCIDENT_DETAIL=""
  # Whatever fails while starting (even a die inside a helper) mends what was already broken.
  undo_failed_start() {
    local rc=$?
    trap - EXIT
    if [[ $rc -ne 0 ]]; then
      echo "incident: $name did not start; undoing it" >&2
      incident_stop "${INCIDENT_DETAIL:-}" || true
    fi
  }
  trap undo_failed_start EXIT
  incident_start
  trap - EXIT
  run_id="$name-$(date -u +%Y%m%dT%H%M%SZ)"
  started="$(now)"
  python3 -I - "$active" "$truth/$run_id.json" "$run_id" "$name" "$started" "$INCIDENT_DETAIL" <<'PY'
import json, os, sys
active, path, run_id, name, started, detail = sys.argv[1:7]
e = os.environ
doc = {
    "run_id": run_id,
    "incident": name,
    "catalog_section": e["INCIDENT_SECTION"],
    "catalog_row": e["INCIDENT_CATALOG_ROW"],
    "cause": e["INCIDENT_CAUSE"],
    "detail": detail,
    "expected_alert": e["INCIDENT_ALERT"],
    "expected_alert_labels": json.loads(e["INCIDENT_ALERT_LABELS"]),
    "alert_fires_within_seconds": int(e["INCIDENT_FIRES_WITHIN"]),
    "alert_resolves_within_seconds": int(e["INCIDENT_RESOLVES_WITHIN"]),
    "started_at": started,
    "stopped_at": None,
}
for p in (path, active):
    with open(p, "w") as f:
        json.dump(doc | ({"truth_file": path} if p == active else {}), f, indent=2)
        f.write("\n")
PY
  echo "incident $name started at $started; $INCIDENT_ALERT should fire within ${INCIDENT_FIRES_WITHIN}s"
  echo "stop it with: make incident-stop NAME=$name"
  exit 0
fi

# stop
[[ -e "$active" ]] || die "$name is not running (no $active)"
detail="$(json_field detail <"$active")"
incident_stop "$detail"
stopped="$(now)"
python3 -I - "$active" "$stopped" <<'PY'
import json, sys
active, stopped = sys.argv[1:3]
doc = json.load(open(active))
path = doc.pop("truth_file")
doc["stopped_at"] = stopped
with open(path, "w") as f:
    json.dump(doc, f, indent=2)
    f.write("\n")
PY
rm -f "$active"
echo "incident $name stopped at $stopped; $INCIDENT_ALERT should resolve within ${INCIDENT_RESOLVES_WITHIN}s"
