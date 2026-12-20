#!/usr/bin/env bash
# AC: alert rules live in platform/alerts/ and pass promtool's check and unit tests.
set -euo pipefail
make --no-print-directory "$PWD/bin/promtool-v3.17.0" >/dev/null
promtool="$PWD/bin/promtool-v3.17.0"
echo "1) $($promtool --version | head -1)"
echo
echo "2) rule files are valid:"
$promtool check rules platform/alerts/rules/*.yml
echo
echo "3) unit tests (alerts fire when they should, stay quiet when they should not):"
$promtool test rules platform/alerts/tests/*.test.yml
echo
echo "4) tests per file:"
for f in platform/alerts/tests/*.test.yml; do
  echo "  $f: $(grep -c '^  - interval:' "$f") scenarios"
done
