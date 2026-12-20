#!/usr/bin/env bash
# evidence-runs-in: images
# AC: a pull request builds the image for both platforms and scans it, but
# cannot push: the build ran with push disabled and the job never logged in
# to the registry, so a push would have been refused anyway.
# Needs PUSH (the value the build step used) and BUILD_OUTCOME.
set -euo pipefail
: "${PUSH?}" "${BUILD_OUTCOME?}"
echo "1) multi-arch build step: $BUILD_OUTCOME, push=$PUSH"
[[ "$PUSH" == "false" ]] || { echo "unexpected: push enabled on a pull request"; exit 1; }
[[ "$BUILD_OUTCOME" == "success" ]] || { echo "the image was not built"; exit 1; }
echo "2) no registry credentials in this job:"
config="${DOCKER_CONFIG:-$HOME/.docker}/config.json"
if [[ -f "$config" ]] && grep -q 'ghcr.io' "$config"; then
  echo "unexpected: logged in to ghcr.io"
  exit 1
fi
echo "  none for ghcr.io"
