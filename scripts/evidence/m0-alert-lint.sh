#!/usr/bin/env bash
# AC: CI rejects an alert without a runbook_url that points to an existing page
# in docs/, and rejects rules that use "or vector(0)".
set -euo pipefail
make --no-print-directory "$PWD/bin/alertlint" >/dev/null
lint="$PWD/bin/alertlint"

echo "1) every rule in platform/alerts/rules passes:"
$lint platform/alerts/rules/*.yml
for f in platform/alerts/rules/*.yml; do
  grep -ho 'runbook_url: .*' "$f" | sort -u | sed "s|^|  $(basename "$f"): |"
done

echo
echo "2) fixtures that must fail:"
expect_fail() {
  local fixture="$1" reason="$2" out
  if out=$($lint "platform/alerts/testdata/$fixture"); then
    echo "unexpected: $fixture passed"
    exit 1
  fi
  grep -q "$reason" <<<"$out" || { echo "$fixture failed for another reason: $out"; exit 1; }
  echo "  $fixture -> ${out#*: }"
}
expect_fail no-runbook.rules.yml "no runbook_url"
expect_fail runbook-missing-page.rules.yml "has no page"
expect_fail or-vector-zero.rules.yml "or vector(0)"
echo "all fixtures failed as expected"
