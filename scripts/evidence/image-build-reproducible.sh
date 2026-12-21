#!/usr/bin/env bash
# AC: building the same commit twice gives the same image ID for every lite service, and the output shows what differs when it does not (issue #93).
# Each service is built twice with BuildKit's default attestations (the baseline, informative) and twice with
# BUILDX_NO_DEFAULT_ATTESTATIONS=1, as platform/lite/build.sh does. Only the second pair decides pass or fail.
# Nothing here exits before the comparison is printed: every failing step is reported and the loop goes on.
set -uo pipefail
source scripts/lib/lite-prometheus.sh
export COMPOSE_PROGRESS=plain

# Needs a Docker daemon (CI has one; agents do not).
docker info >/dev/null 2>&1 || { echo "no Docker daemon: this evidence needs one"; exit 1; }
echo "docker: $(docker version --format '{{.Server.Version}}' 2>&1) image store: $(docker info --format '{{.DriverStatus}}' 2>&1 | tr -d '\n')"
echo "buildx: $(docker buildx version 2>&1 | head -1)"
echo "compose: $(docker compose version 2>&1 | head -1)"

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# Facts about one image, one "key: value" per line, stable to diff. Never fails.
describe() {
  local image=$1
  docker image inspect "$image" 2>&1 | python3 -c '
import json, sys
raw = sys.stdin.read()
try:
    i = json.loads(raw)[0]
except Exception:
    print("inspect failed:", raw.strip()[:300]); sys.exit()
print("id:", i.get("Id"))
print("created:", i.get("Created"))
print("layers:", ",".join(i.get("RootFS", {}).get("Layers", [])))
print("labels:", json.dumps(i.get("Config", {}).get("Labels"), sort_keys=True))
print("repo-digests:", i.get("RepoDigests"))
print("descriptor:", json.dumps(i.get("Descriptor"), sort_keys=True))' || echo "inspect: python failed"
  echo "index:"
  docker buildx imagetools inspect "$image" --raw 2>&1 | python3 -c '
import json, sys
raw = sys.stdin.read()
try:
    d = json.loads(raw)
except ValueError:
    print("  (not available: " + raw.strip()[:200] + ")"); sys.exit()
print("  mediaType:", d.get("mediaType"))
for m in d.get("manifests", []):
    print("  manifest:", m.get("digest"), json.dumps(m.get("platform")), json.dumps(m.get("annotations"), sort_keys=True))
if "config" in d:
    print("  config digest:", d["config"]["digest"])' || echo "  (index: python failed)"
  return 0
}

# build_twice <service> <image> <tag>: builds twice, prints both descriptions and the diff.
# Returns 0 when the two builds are identical, 1 otherwise (build failures count as different).
build_twice() {
  local svc=$1 image=$2 tag=$3 n
  for n in 1 2; do
    if ! lite_compose build "$svc" >"$work/$svc.$tag.log.$n" 2>&1; then
      tail -n 30 "$work/$svc.$tag.log.$n" | sed 's/^/  | /'
      echo "  FAILED: $tag build $n of $svc"
      return 1
    fi
    describe "$image" >"$work/$svc.$tag.$n" 2>&1
    echo "-- $tag build $n"; sed 's/^/  /' "$work/$svc.$tag.$n"
  done
  if diff "$work/$svc.$tag.1" "$work/$svc.$tag.2" >"$work/$svc.$tag.diff"; then
    echo "-> $tag: SAME image ID"
    return 0
  fi
  echo "-> $tag: DIFFERENT image ID; what differs between the two builds:"
  sed 's/^/  /' "$work/$svc.$tag.diff"
  return 1
}

services="$(lite_compose config --format json | python3 -c '
import json, sys
for n, s in sorted(json.load(sys.stdin)["services"].items()):
    if "build" in s and s.get("image"):
        print(n, s["image"])')"
[[ -n "$services" ]] || { echo "no service built from source found"; exit 1; }

failed=""
while read -r svc image; do
  echo
  echo "== $svc ($image)"
  (unset BUILDX_NO_DEFAULT_ATTESTATIONS; build_twice "$svc" "$image" "default-attestations") || echo "(baseline differs, or failed: informative only)"
  (export BUILDX_NO_DEFAULT_ATTESTATIONS=1; build_twice "$svc" "$image" "no-attestations") || failed+="$svc "
done <<<"$services"

echo
if [[ -n "$failed" ]]; then
  echo "not reproducible even without attestations: $failed"
  exit 1
fi
echo "every service gives the same image ID when built twice without attestations"
