#!/usr/bin/env bash
# Fails fast, with a hint, when Docker is not reachable, instead of letting
# compose fail halfway. Warns when the Docker VM is too small for the lite profile.
set -euo pipefail
endpoint="${DOCKER_HOST:-context $(docker context show 2>/dev/null || echo default)}"
if ! info=$(docker info --format '{{.NCPU}} {{.MemTotal}}' 2>&1); then
  cat >&2 <<MSG
Docker is not reachable ($endpoint):
  ${info##*$'\n'}

On macOS with Colima, a profile only for Recadia keeps it apart from other work
(docs/operations/local-platform.md#docker-on-macos):
  colima start recadia --cpu 4 --memory 8 --disk 60 --vm-type vz --mount-type virtiofs
  export DOCKER_HOST="unix://\$HOME/.colima/recadia/docker.sock"
If the VM is running but its socket does not answer, restart it: colima restart recadia
MSG
  exit 1
fi
read -r cpus mem <<<"$info"
gib=$((mem / 1024 / 1024 / 1024))
if (( gib < 4 )); then
  echo "warning: the Docker VM has ${gib} GiB of memory; the lite profile wants at least 4 (8 to build and test)" >&2
fi
echo "docker: $endpoint, $cpus CPUs, ${gib} GiB"
