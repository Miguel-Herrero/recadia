#!/usr/bin/env bash
# AC: a pull request builds the image for both platforms and scans it, but
# cannot push: the build ran with push disabled and the job never logged in
# to the registry, so a push would have been refused anyway.
# Needs PUSH (the value the build step used) and BUILD_DIGEST.
set -euo pipefail
: "${PUSH?}" "${BUILD_DIGEST?}"
echo "1) build step: push=$PUSH, image built: ${BUILD_DIGEST:-<none>}"
[[ "$PUSH" == "false" ]] || { echo "unexpected: push enabled on a pull request"; exit 1; }
[[ -n "$BUILD_DIGEST" ]] || { echo "the image was not built"; exit 1; }
echo "2) no registry credentials in this job:"
config="${DOCKER_CONFIG:-$HOME/.docker}/config.json"
if [[ -f "$config" ]] && grep -q 'ghcr.io' "$config"; then
  echo "unexpected: logged in to ghcr.io"
  exit 1
fi
echo "  none for ghcr.io"
