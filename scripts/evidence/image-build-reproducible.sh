#!/usr/bin/env bash
# AC: building the same commit twice gives the same image ID for every lite service, and the output shows what differs when it does not (issue #93).
set -euo pipefail
source scripts/lib/lite-prometheus.sh
export COMPOSE_PROGRESS=plain

# Needs a Docker daemon (CI has one; agents do not).
docker info >/dev/null 2>&1 || { echo "no Docker daemon: this evidence needs one"; exit 1; }
echo "docker: $(docker version --format '{{.Server.Version}}') image store: $(docker info --format '{{.DriverStatus}}' | tr -d '\n')"
echo "buildx: $(docker buildx version 2>&1 | head -1)"

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# Facts about one image, one "key: value" per line, stable to diff.
describe() {
  local image=$1
  docker image inspect "$image" | python3 -c '
import json, sys
i = json.load(sys.stdin)[0]
print("id:", i["Id"])
print("created:", i.get("Created"))
print("layers:", ",".join(i.get("RootFS", {}).get("Layers", [])))
print("labels:", json.dumps(i.get("Config", {}).get("Labels"), sort_keys=True))
print("repo-digests:", i.get("RepoDigests"))
print("descriptor:", json.dumps(i.get("Descriptor"), sort_keys=True))'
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
    print("  config digest:", d["config"]["digest"])'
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
  lite_compose build "$svc" >"$work/$svc.log" 2>&1 || { sed 's/^/  /' "$work/$svc.log"; echo "  FAILED: build 1"; failed+="$svc "; continue; }
  describe "$image" >"$work/$svc.1"
  lite_compose build "$svc" >>"$work/$svc.log" 2>&1 || { sed 's/^/  /' "$work/$svc.log"; echo "  FAILED: build 2"; failed+="$svc "; continue; }
  describe "$image" >"$work/$svc.2"
  echo "-- build 1"; sed 's/^/  /' "$work/$svc.1"
  echo "-- build 2"; sed 's/^/  /' "$work/$svc.2"
  if diff "$work/$svc.1" "$work/$svc.2" >"$work/$svc.diff"; then
    echo "-> SAME image ID"
  else
    echo "-> DIFFERENT image ID; what differs between the two builds:"
    sed 's/^/  /' "$work/$svc.diff"
    failed+="$svc "
  fi
done <<<"$services"

echo
if [[ -n "$failed" ]]; then
  echo "not reproducible: $failed"
  exit 1
fi
echo "every service gives the same image ID when built twice"
