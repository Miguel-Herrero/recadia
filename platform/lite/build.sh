#!/usr/bin/env bash
# Builds the image of a lite service only when its build context changed since the last build here
# (or the image is gone), so a second `make up` finds the same image IDs and recreates nothing.
# Letting `docker compose up --build` rebuild every time can hand a service a new image ID even
# when nothing changed, and compose recreates a container whose image ID moved (issue #60).
#
# Issue #93: the best-supported cause of the moving image ID is the build attestation (provenance,
# with a build timestamp and invocation id) that BuildKit attaches on every build when Docker uses
# the containerd image store. Compose has no build key for it, so it is turned off where the build
# runs: BUILDX_NO_DEFAULT_ATTESTATIONS=1 below. `make evidence AC=image-build-reproducible` builds
# twice with and twice without it and prints the comparison that confirms or refutes this.
export BUILDX_NO_DEFAULT_ATTESTATIONS=1
#
# The fingerprint of a service is the content of every file in its build context. It is kept in
# platform/lite/.state/build/<service> (git-ignored) after a successful build.
# Needs ENV_FILE (the compose env file). Run from `make up`.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
state="$here/.state/build"
mkdir -p "$state"
compose=(docker compose -f "$here/compose.yaml" --env-file "${ENV_FILE:?ENV_FILE is not set}" --profile services)

fingerprint() {
  (cd "$1" && find . -type f -not -path './.git/*' -print0 | LC_ALL=C sort -z | xargs -0 shasum -a 256 | shasum -a 256 | cut -d' ' -f1)
}

# One "<service> <context> <image>" line per service that is built from source.
"${compose[@]}" config --format json | python3 -c '
import json, sys
for name, svc in sorted(json.load(sys.stdin)["services"].items()):
    if "build" in svc:
        print(name, svc["build"]["context"], svc.get("image", ""))' |
  while read -r service context image; do
    now="$(fingerprint "$context")"
    if [[ -n "$image" ]] && docker image inspect "$image" >/dev/null 2>&1 && [[ "$(cat "$state/$service" 2>/dev/null)" == "$now" ]]; then
      echo "build: $service unchanged, image kept"
      continue
    fi
    echo "build: $service changed or has no image, building"
    rm -f "$state/$service"
    "${compose[@]}" build "$service"
    printf '%s\n' "$now" >"$state/$service"
  done
