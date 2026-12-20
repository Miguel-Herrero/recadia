#!/usr/bin/env bash
# Applies the migrations of every service (services/*/migrations) to the lite MySQL. Idempotent.
# Usage: migrate.sh <atlas binary>   (environment from the lite env file: MYSQL_ROOT_PASSWORD, MYSQL_PORT, ENV_FILE)
#
# Services share the database "recadia" unless one asks for its own: a file
# services/<name>/migrations/lite-database holding a database name. A service needs one when its
# table names would clash with another's (every service has an outbox), or when Atlas would
# otherwise mix the migration histories of two services in one database.
set -euo pipefail
atlas="${1:?usage: migrate.sh <atlas>}"
root="$(cd "$(dirname "$0")/../.." && pwd)"
export ATLAS_NO_UPDATE_NOTIFIER=1
for dir in "$root"/services/*/migrations; do
  [[ -d "$dir" ]] || continue
  db=recadia
  if [[ -f "$dir/lite-database" ]]; then
    db="$(tr -d '[:space:]' <"$dir/lite-database")"
    [[ "$db" =~ ^[a-z][a-z0-9_]*$ ]] || { echo "migrate: $dir/lite-database must hold a database name (lowercase letters, digits, underscores)" >&2; exit 1; }
    docker compose -f "$root/platform/lite/compose.yaml" --env-file "${ENV_FILE:?}" exec -T mysql \
      mysql -uroot -p"${MYSQL_ROOT_PASSWORD:?}" -e "CREATE DATABASE IF NOT EXISTS \`$db\`" 2>/dev/null
  fi
  "$atlas" migrate apply --dir "file://$dir" \
    --url "mysql://root:${MYSQL_ROOT_PASSWORD:?}@127.0.0.1:${MYSQL_PORT:-3306}/$db" >/dev/null
  echo "migrate: ${dir#"$root"/} -> $db"
done
