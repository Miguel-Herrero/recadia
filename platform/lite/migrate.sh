#!/usr/bin/env bash
# Applies the migrations of every service (services/*/migrations) to the lite MySQL. Idempotent.
# Usage: migrate.sh <atlas binary>   (environment from the lite env file: MYSQL_ROOT_PASSWORD, MYSQL_PORT)
set -euo pipefail
atlas="${1:?usage: migrate.sh <atlas>}"
root="$(cd "$(dirname "$0")/../.." && pwd)"
export ATLAS_NO_UPDATE_NOTIFIER=1
for dir in "$root"/services/*/migrations; do
  [[ -d "$dir" ]] || continue
  "$atlas" migrate apply --dir "file://$dir" \
    --url "mysql://root:${MYSQL_ROOT_PASSWORD:?}@127.0.0.1:${MYSQL_PORT:-3306}/recadia" >/dev/null
  echo "migrate: ${dir#"$root"/}"
done
