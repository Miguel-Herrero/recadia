#!/usr/bin/env bash
# Rewrites atlas.sum after adding or changing a migration: Atlas refuses to
# apply a directory whose checksums do not match its files.
# Usage: migrate-hash.sh <atlas> [<dir>...]  (default: every service's migrations)
set -euo pipefail
atlas="$1"
shift
export ATLAS_NO_UPDATE_NOTIFIER=1
root="$(git rev-parse --show-toplevel)"
dirs=("$@")
if [[ ${#dirs[@]} -eq 0 ]]; then
  while IFS= read -r d; do dirs+=("$d"); done < <(
    find "$root/services" "$root/platform/template" -type d -name migrations -not -path '*/testdata/*' 2>/dev/null | sort)
fi
for dir in "${dirs[@]}"; do
  "$atlas" migrate hash --dir "file://$dir"
  echo "migrate-hash: ${dir#"$root"/}/atlas.sum"
done
