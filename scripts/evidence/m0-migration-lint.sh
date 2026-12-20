#!/usr/bin/env bash
# AC: migrations are validated and linted on a throwaway MySQL in CI, and a
# migration adding a NOT NULL column without a default fails.
set -euo pipefail
make --no-print-directory "$PWD/bin/atlas-v1.4.0"
atlas="$PWD/bin/atlas-v1.4.0"

echo "1) the template's migrations pass:"
scripts/migrate-lint.sh "$atlas" "" "$PWD/platform/template/service/migrations"

echo
echo "2) the fixture adding a NOT NULL column without a default must fail:"
if out=$(scripts/migrate-lint.sh "$atlas" "" "$PWD/platform/atlas/testdata/not-null" 2>&1); then
  echo "$out"
  echo "unexpected: the fixture passed"
  exit 1
fi
echo "$out"
grep -Eiq 'null|default' <<<"$out" || { echo "failed for another reason"; exit 1; }
echo "fixture failed as expected"
