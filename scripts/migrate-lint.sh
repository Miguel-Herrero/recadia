#!/usr/bin/env bash
# Validates and lints every service's migrations on a throwaway MySQL in Docker.
# Linting replays every migration on an empty database first, so it is also
# the dry run. Usage: migrate-lint.sh <atlas> [<git base ref>] [<dir>...]
set -euo pipefail
atlas="$1"
base="${2:-}"
shift $(( $# > 1 ? 2 : 1 ))
export ATLAS_NO_UPDATE_NOTIFIER=1
root="$(git rev-parse --show-toplevel)"
config="file://$root/platform/atlas/atlas.hcl"
dev_url="docker://mysql/8.4/dev"

dirs=("$@")
if [[ ${#dirs[@]} -eq 0 ]]; then
  while IFS= read -r d; do dirs+=("$d"); done < <(
    find "$root/services" "$root/platform/template" -type d -name migrations -not -path '*/testdata/*' 2>/dev/null | sort)
fi
if [[ ${#dirs[@]} -eq 0 ]]; then
  echo "migrate-lint: no migrations"
  exit 0
fi

for dir in "${dirs[@]}"; do
  echo "migrate-lint: ${dir#"$root"/}"
  "$atlas" migrate validate --dir "file://$dir" --dev-url "$dev_url"
  if [[ -n "$base" ]]; then
    "$atlas" migrate lint -c "$config" --dir "file://$dir" --dev-url "$dev_url" \
      --git-base "$base" --git-dir "$root"
  else
    "$atlas" migrate lint -c "$config" --dir "file://$dir" --dev-url "$dev_url" --latest 1
  fi
done
