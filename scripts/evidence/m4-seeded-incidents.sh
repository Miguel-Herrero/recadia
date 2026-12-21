#!/usr/bin/env bash
# AC: seeded incidents start and stop with one command, fire their expected alert in time, resolve after the stop, leave the city as it was, and write their ground truth outside the checkout.
# Needs Docker: it runs every incident in the lite profile (about 40 minutes), so run it once.
set -Eeuo pipefail
trap 'echo "  FAILED at line $LINENO: $BASH_COMMAND" >&2' ERR
source scripts/lib/lite-prometheus.sh
defs=platform/incidents
catalog=docs/reference/incident-catalog.md
truth="$(mktemp -d)"
export INCIDENT_TRUTH_DIR="$truth"
names=$(scripts/incident.sh list)
cleanup() {
  for n in $names; do
    [[ -e "$truth/$n.active" ]] && scripts/incident.sh stop "$n" >/dev/null 2>&1 || true
  done
  rm -rf "$truth"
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
# <alert> [<labels json>]: only the incident's own series count, not another service's.
is_firing() { [[ $(alert_state "$1" "${2:-}") == firing ]]; }
is_inactive() { [[ $(alert_state "$1" "${2:-}") == inactive ]]; }
show_alerts() { prom_get /api/v1/alerts 2>&1 | head -c 3000 || true; echo; }
var() { # <incident> <variable>: the value a definition gives
  # shellcheck disable=SC1090
  (source "$defs/$1.sh"; printf '%s' "${!2}")
}
healthy_services() { lite_compose ps --format '{{.Service}} {{.State}} {{.Health}}' | sort; }
as_before() { [[ "$(healthy_services)" == "$before" ]]; }

echo "1) at least three incidents, from at least two sections of the catalog, each naming an alert rule that exists:"
count=$(wc -w <<<"$names")
sections=$(for n in $names; do var "$n" INCIDENT_SECTION; echo; done | sort -u | grep -c .)
echo "  incidents: $count ($(tr '\n' ' ' <<<"$names")); sections: $sections"
(( count >= 3 && sections >= 2 ))
for n in $names; do
  alert=$(var "$n" INCIDENT_ALERT)
  grep -qE "^ *- alert: $alert\$" platform/alerts/rules/*.yml || { echo "  $n: no alert rule named $alert"; exit 1; }
  [[ $(var "$n" INCIDENT_FIRES_WITHIN) =~ ^[0-9]+$ && $(var "$n" INCIDENT_RESOLVES_WITHIN) =~ ^[0-9]+$ ]] ||
    { echo "  $n: its time limits are not numbers"; exit 1; }
  echo "  $n -> $alert"
done

echo
echo "2) the catalog marks each one with its section, row and commands:"
for n in $names; do
  for c in "make incident NAME=$n" "make incident-stop NAME=$n"; do
    grep -qF "$c\`" "$catalog" || { echo "  $catalog does not list \`$c\`"; exit 1; }
  done
  grep -qF "| $(var "$n" INCIDENT_CATALOG_ROW) |" "$catalog" || { echo "  $n: its catalog row is not in the catalog"; exit 1; }
  grep -qF "$(var "$n" INCIDENT_SECTION)" "$catalog" || { echo "  $n: its section is not in the catalog"; exit 1; }
done
echo "  every incident is listed under Seeded incidents with its commands"

echo
echo "3) the runner refuses a truth directory inside the checkout, and an unknown name, before touching anything:"
refusal=$(INCIDENT_TRUTH_DIR="$PWD/.evidence/truth" scripts/incident.sh start courier-location-down 2>&1) &&
  { echo "  it accepted a truth directory inside the checkout"; exit 1; }
grep -q 'inside the checkout' <<<"$refusal"
rm -rf "$PWD/.evidence/truth"
if scripts/incident.sh start no-such-incident 2>/dev/null; then echo "  it accepted an unknown incident"; exit 1; fi
echo "  both refused"

echo
echo "4) every incident, in the lite profile:"
make --no-print-directory up >/dev/null
wait_for "dispatch holds no open orders" 60 require_quiet_dispatch
before=$(healthy_services)
for n in $names; do
  alert=$(var "$n" INCIDENT_ALERT)
  echo
  labels=$(var "$n" INCIDENT_ALERT_LABELS)
  echo "  --- $n ($alert $labels)"
  wait_for "$alert is quiet before the start" 240 is_inactive "$alert" "$labels" ||
    { echo "  $alert is not inactive before the start; alerts now:"; show_alerts; exit 1; }
  make --no-print-directory incident NAME="$n"
  wait_for "$alert is firing" "$(var "$n" INCIDENT_FIRES_WITHIN)" is_firing "$alert" "$labels" ||
    { echo "  $alert never fired; alerts now:"; show_alerts; exit 1; }
  if make --no-print-directory incident NAME="$n" >/dev/null 2>&1; then echo "  a second start was accepted"; exit 1; fi
  make --no-print-directory incident-stop NAME="$n"
  wait_for "$alert is resolved" "$(var "$n" INCIDENT_RESOLVES_WITHIN)" is_inactive "$alert" "$labels" ||
    { echo "  $alert did not resolve; alerts now:"; show_alerts; exit 1; }

  files=("$truth"/"$n"-*.json)
  [[ ${#files[@]} -eq 1 && ! -e "$truth/$n.active" ]] || { echo "  expected one ground-truth file and no .active file"; exit 1; }
  python3 -I - "${files[0]}" "$n" "$alert" <<'PY'
import datetime, json, sys
path, name, alert = sys.argv[1:4]
d = json.load(open(path))
assert d["incident"] == name and d["expected_alert"] == alert, d
for k in ("cause", "catalog_section", "catalog_row", "alert_fires_within_seconds"):
    assert d[k], k
t = lambda s: datetime.datetime.fromisoformat(s.replace("Z", "+00:00"))
assert t(d["started_at"]) < t(d["stopped_at"]), "started_at must precede stopped_at"
print("  ground truth:", path.rsplit("/", 1)[1], "| cause:", d["cause"])
PY
  wait_for "dispatch holds no open orders again" 90 require_quiet_dispatch
  wait_for "every service is as before" 120 as_before
done

echo
echo "5) the ground truth was written outside the checkout:"
case "$truth/" in "$PWD"/*) echo "  $truth is inside the checkout"; exit 1 ;; esac
echo "  $truth is outside $PWD"
