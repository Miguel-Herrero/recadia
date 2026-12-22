#!/usr/bin/env bash
# AC: a second make up with nothing changed recreates no container and reports every service Running; a change to one service's source recreates that service and only that one.
set -euo pipefail
source scripts/lib/lite-prometheus.sh
export COMPOSE_PROGRESS=plain
# The probe must change the compiled binary, not only the build fingerprint: builds are reproducible
# (#96), so a file that never reaches the image rebuilds to the same image ID and compose rightly
# leaves the container alone. An init() that stores a fresh string in the environment is kept by the linker.
probe=services/city-view/cmd/city-view/zz_idempotent_probe.go

# The hypothesis behind issue #60: a cached rebuild of an unchanged service gives it a new image ID.
# Always printed, pass or fail, and it never changes the result. It builds with the plain compose
# command `make up` used before build.sh, twice, so it runs last (it moves the image tags).
hypothesis() {
  echo
  echo "4) hypothesis: does a cached rebuild of an unchanged service change its image ID?"
  local svc image first second
  for svc in city-view orders city-sim; do
    image="$(lite_compose config --format json | python3 -c 'import json,sys; print(json.load(sys.stdin)["services"].get(sys.argv[1], {}).get("image", ""))' "$svc" 2>&1)" || image=""
    if [[ -z "$image" ]]; then echo "  $svc: no image name found, skipped"; continue; fi
    lite_compose build "$svc" >/dev/null 2>&1 || { echo "  $svc: first build failed"; continue; }
    first="$(docker image inspect --format '{{.Id}}' "$image" 2>&1)"
    lite_compose build "$svc" >/dev/null 2>&1 || { echo "  $svc: second build failed"; continue; }
    second="$(docker image inspect --format '{{.Id}}' "$image" 2>&1)"
    if [[ "$first" == "$second" ]]; then verdict="SAME"; else verdict="DIFFERENT"; fi
    echo "  $svc: build 1 ${first:0:19}, build 2 ${second:0:19} -> $verdict"
  done
}
finish() {
  local status=$?
  rm -f "$probe"
  hypothesis || true
  exit "$status"
}
trap finish EXIT

# "<service> <container id> <image id> <started at>" for every container of the lite project.
snapshot() {
  local id
  for id in $(lite_compose ps -q); do
    docker inspect --format '{{index .Config.Labels "com.docker.compose.service"}} {{.Id}} {{.Image}} {{.State.StartedAt}}' "$id"
  done | sort
}
# The services whose container id differs between two snapshots.
recreated() { join -j1 -o 1.1,1.2,2.2 <(awk '{print $1, $2}' <<<"$1") <(awk '{print $1, $2}' <<<"$2") | awk '$2 != $3 {print $1}'; }
explain() {
  echo "  image ID of each service before and after:"
  join -j1 -o 1.1,1.3,2.3 <(echo "$1") <(echo "$2") | sed 's/^/    /'
  echo "  docker compose events of the call:"
  sed 's/^/    /' "$3"
}

echo "1) first make up:"
make --no-print-directory up >/dev/null
before="$(snapshot)"
echo "$before" | awk '{print "  " $1 " " substr($2, 1, 12) " image " substr($3, 8, 12)}'

echo
echo "2) second make up, nothing changed:"
events=$(mktemp); out=$(mktemp)
docker compose -f platform/lite/compose.yaml --env-file "${ENV_FILE:-.env.example}" --profile services events --json >"$events" 2>&1 &
watcher=$!
make --no-print-directory up >"$out" 2>&1 || { cat "$out"; kill "$watcher" 2>/dev/null || true; exit 1; }
sleep 1; kill "$watcher" 2>/dev/null || true; wait "$watcher" 2>/dev/null || true
after="$(snapshot)"
changed="$(recreated "$before" "$after")"
if [[ -n "$changed" ]]; then
  echo "  FAILED: recreated: $(tr '\n' ' ' <<<"$changed")"
  explain "$before" "$after" "$events"
  echo "  output of the second call:"; sed 's/^/    /' "$out"
  exit 1
fi
echo "  no container recreated"
for s in $(lite_compose config --services); do
  grep -Eq "Container .*-$s-1 +Running" "$out" || { echo "  FAILED: $s is not reported Running"; sed 's/^/    /' "$out"; exit 1; }
done
echo "  every service reported Running"

echo
echo "3) a change to the source of city-view recreates city-view and only it:"
printf 'package main\n\nimport "os"\n\nfunc init() {\n\t_ = os.Setenv("ZZ_IDEMPOTENT_PROBE", "%s%s")\n}\n' "$RANDOM" "$RANDOM" >"$probe"
before="$after"
echo "  city-view image before: $(awk '$1 == "city-view" {print $3}' <<<"$before")"
make --no-print-directory up >"$out" 2>&1 || { cat "$out"; exit 1; }
after="$(snapshot)"
echo "  city-view image after:  $(awk '$1 == "city-view" {print $3}' <<<"$after")"
changed="$(recreated "$before" "$after" | tr '\n' ' ')"
[[ "$changed" == "city-view " ]] || { echo "  FAILED: recreated: '${changed}', expected only city-view"; explain "$before" "$after" /dev/null; sed 's/^/    /' "$out"; exit 1; }
echo "  recreated: $changed"
