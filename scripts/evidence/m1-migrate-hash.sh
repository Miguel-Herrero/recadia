#!/usr/bin/env bash
# AC: after adding a migration, make migrate-hash rewrites atlas.sum so Atlas
# accepts the directory; without it, validation fails on the checksum.
set -euo pipefail
make --no-print-directory "$PWD/bin/atlas-v1.4.0"
atlas="$PWD/bin/atlas-v1.4.0"
export ATLAS_NO_UPDATE_NOTIFIER=1
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
cp -R platform/template/service/migrations "$tmp/migrations"
printf 'ALTER TABLE `items` ADD COLUMN `note` varchar(64) NULL;\n' >"$tmp/migrations/20991231000001_add_note.sql"

echo "1) a new migration without a new atlas.sum is refused:"
if out="$("$atlas" migrate validate --dir "file://$tmp/migrations" --dev-url docker://mysql/8.4/dev 2>&1)"; then
  echo "  unexpected: it was accepted"; exit 1
fi
echo "  $out" | head -2
grep -qi 'checksum' <<<"$out" || { echo "  failed for another reason"; exit 1; }

echo
echo "2) make migrate-hash rewrites it, and the directory is accepted:"
make --no-print-directory migrate-hash DIR="$tmp/migrations" | sed "s|$tmp/||; s/^/  /"
"$atlas" migrate validate --dir "file://$tmp/migrations" --dev-url docker://mysql/8.4/dev
echo "  ok: validate passes"
