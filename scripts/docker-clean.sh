#!/usr/bin/env bash
# Frees what Recadia's Docker builds leave behind: the build cache and dangling
# images. Containers, volumes and tagged images stay, so the lite profile keeps
# running and its data. On macOS with Colima it then trims the VM's disks:
# a VM disk grows and never gives space back to the Mac until it is trimmed.
set -euo pipefail
profile="${COLIMA_PROFILE:-recadia}"
if [[ "$(uname)" == Darwin && "${DOCKER_HOST:-}" != *"/.colima/$profile/"* ]]; then
  cat >&2 <<MSG
docker-clean: DOCKER_HOST does not point at the Colima profile "$profile" (${DOCKER_HOST:-unset}).
It prunes the whole daemon's build cache, so it refuses to run on a VM shared with other work:
  export DOCKER_HOST="unix://\$HOME/.colima/$profile/docker.sock"
MSG
  exit 2
fi
host_disk() { du -sk "$HOME/.colima/_lima/_disks/colima-$profile" "$HOME/.colima/_lima/colima-$profile" 2>/dev/null | awk '{s+=$1} END {printf "%.1f GiB", s/1048576}'; }
[[ "$(uname)" != Darwin ]] || echo "VM disks on the Mac before: $(host_disk)"
docker builder prune -af | tail -1
docker image prune -f | tail -1
if [[ "$(uname)" == Darwin ]] && command -v colima >/dev/null; then
  colima ssh -p "$profile" -- sudo fstrim -a
  echo "VM disks on the Mac after:  $(host_disk)"
fi
