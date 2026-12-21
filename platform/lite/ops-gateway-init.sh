#!/usr/bin/env bash
# Creates the two MySQL accounts of the ops gateway in the lite profile (services/ops-gateway/grants.sql):
# one that can only read the columns its operations need, one that can only add to its audit log.
# Idempotent. Runs after the migrations, because column grants need the tables.
# Environment: ENV_FILE, OPS_READER_PASSWORD, OPS_AUDIT_PASSWORD, MYSQL_ROOT_PASSWORD.
set -euo pipefail
root="$(cd "$(dirname "$0")/../.." && pwd)"
: "${OPS_READER_PASSWORD:?set in the env file}" "${OPS_AUDIT_PASSWORD:?set in the env file}"
for p in "$OPS_READER_PASSWORD" "$OPS_AUDIT_PASSWORD"; do
  [[ "$p" =~ ^[A-Za-z0-9_.-]+$ ]] || { echo "ops-gateway-init: the passwords may only hold letters, digits and _ . -" >&2; exit 1; }
done
sed -e "s/__OPS_READER_PASSWORD__/$OPS_READER_PASSWORD/g" -e "s/__OPS_AUDIT_PASSWORD__/$OPS_AUDIT_PASSWORD/g" \
  "$root/services/ops-gateway/grants.sql" |
  docker compose -f "$root/platform/lite/compose.yaml" --env-file "${ENV_FILE:?}" exec -T mysql \
    mysql -uroot -p"${MYSQL_ROOT_PASSWORD:?}" 2>/dev/null
echo "ops-gateway-init: accounts ops_reader and ops_audit ready"
