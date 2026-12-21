#!/usr/bin/env bash
# Plays a city-sim scenario in the city-sim service of the lite profile and waits until it is over.
# Usage: scripts/sim.sh <scenario> [seed [speed]]    (seed and speed 0 keep the scenario's own)
# Prints the report of the run. Exits 0 when the run passed the checks of its scenario.
set -euo pipefail
scenario="${1:-}"
seed="${2:-0}"
speed="${3:-0}"
[[ "$scenario" =~ ^[a-z][a-z0-9-]{1,40}$ ]] || { echo "usage: scripts/sim.sh <scenario> [seed [speed]]" >&2; exit 2; }
[[ "$seed" =~ ^[0-9]+$ && "$speed" =~ ^[0-9]+(\.[0-9]+)?$ ]] || { echo "seed is a whole number and speed a number" >&2; exit 2; }
set -a; source "${ENV_FILE:-.env.example}"; set +a
# SIM_URL points it at another city-sim, such as the one of the pull request environment.
url="${SIM_URL:-http://127.0.0.1:${CITY_SIM_HTTP_PORT:-8083}}"

field() { python3 -c 'import json,sys; v=json.load(sys.stdin).get(sys.argv[1], ""); print(v if not isinstance(v, list) else "\n".join(v))' "$1"; }

started=$(curl -s -w '\n%{http_code}' -X POST "$url/v1/runs" -H 'Content-Type: application/json' \
  -d "{\"scenario\":\"$scenario\",\"seed\":$seed,\"speed\":$speed}")
code="${started##*$'\n'}"; body="${started%$'\n'*}"
if [[ "$code" != 202 ]]; then
  echo "city-sim refused the run ($code): $(field error <<<"$body")" >&2
  exit 1
fi
id=$(field id <<<"$body")
echo "run $id of $scenario started: $(field orders_planned <<<"$body") orders planned, about $(field expected_duration <<<"$body") to play"

start=$SECONDS
while :; do
  status=$(curl -sf "$url/v1/runs/$id")
  state=$(field state <<<"$status")
  [[ "$state" == running ]] || break
  printf '  playing, %ds\n' "$((SECONDS - start))"
  sleep 15
done

field summary <<<"$status"
problems=$(field problems <<<"$status")
[[ -z "$problems" ]] || sed 's/^/CHECK FAILED: /' <<<"$problems"
case "$state" in
  passed) echo "PASS" ;;
  failed) echo "FAIL: the run did not meet the checks of $scenario" >&2; exit 1 ;;
  *) echo "FAIL: the run $state: $(field error <<<"$status")" >&2; exit 1 ;;
esac
