#!/usr/bin/env bash
# AC: an alert fires when the oldest unpublished outbox entry stays over 2 minutes for 2 minutes, links to an existing runbook, and has promtool tests for firing and not firing.
set -euo pipefail
rules=platform/alerts/rules/orders-outbox.rules.yml
tests=platform/alerts/tests/orders-outbox.test.yml
make --no-print-directory "$PWD/bin/promtool-v3.17.0" >/dev/null
promtool="$PWD/bin/promtool-v3.17.0"

echo "1) the rule is valid and has the threshold and duration of the criterion:"
$promtool check rules "$rules"
grep -q '^        expr: |' "$rules"
grep -q 'orders_outbox_oldest_pending_age_seconds' "$rules"
grep -qE '^          max by \(job\) \(orders_outbox_oldest_pending_age_seconds\{job="orders"\}\) > 120$' "$rules"
grep -qE '^        for: 2m$' "$rules"
echo "  over 120 s (2 minutes), for 2m"

echo
echo "2) it links to a runbook that exists in docs/runbooks:"
url=$(grep -oE 'runbook_url: *[^ ]+' "$rules" | sed 's/runbook_url: *//')
echo "  $url"
slug=$(basename "$url")
[[ -f "docs/runbooks/$slug.md" ]] || { echo "  no docs/runbooks/$slug.md"; exit 1; }
grep -q "OrdersOutboxOldestEntryTooOld" "docs/runbooks/$slug.md"
grep -q "$slug.md" docs/runbooks/index.md
grep -q "runbooks/$slug.md" mkdocs.yml
echo "  docs/runbooks/$slug.md exists, names the alert, and is in the index and the nav"

echo
echo "3) the promtool tests pass, and they cover firing and not firing:"
$promtool test rules "$tests"
firing=$(grep -c 'exp_labels' "$tests")
quiet=$(grep -c 'exp_alerts: \[\]' "$tests")
echo "  expectations that fire: $firing; that stay quiet: $quiet"
(( firing >= 1 && quiet >= 1 ))

echo
echo "4) the test fails when the rule is wrong (threshold raised to 600 s):"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir "$tmp/rules" "$tmp/tests"
sed 's/> 120$/> 600/' "$rules" >"$tmp/rules/orders-outbox.rules.yml"
cp "$tests" "$tmp/tests/orders-outbox.test.yml"
if $promtool test rules "$tmp/tests/orders-outbox.test.yml" >/dev/null 2>&1; then
  echo "  the tests still pass with a wrong threshold: they prove nothing"
  exit 1
fi
echo "  the tests fail, as they should"

echo
echo "5) the repository's alert check passes (alertlint: runbook page exists, no or vector(0)):"
make --no-print-directory alerts-check
