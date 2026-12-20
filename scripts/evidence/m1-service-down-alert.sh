#!/usr/bin/env bash
# AC: one alert fires for any expected service that stopped reporting for 3 minutes, names the service, links to a runbook in docs/runbooks, and has promtool tests for firing and quiet.
set -euo pipefail
rules=platform/alerts/rules/service-down.rules.yml
tests=platform/alerts/tests/service-down.test.yml
make --no-print-directory "$PWD/bin/promtool-v3.17.0" >/dev/null
promtool="$PWD/bin/promtool-v3.17.0"

echo "1) the rule is valid, uses a signal every service sends, a 3 minute window, and names the service:"
$promtool check rules "$rules"
grep -qE 'alert: ServiceDown$' "$rules"
grep -qE 'count_over_time\(target_info\[3m\]\)' "$rules"
grep -q '{{ \$labels.job }}' "$rules"
[[ $(grep -c '^      - alert:' "$rules") -eq 1 ]]
echo "  one alert, target_info over 3m, summary names the job"

echo
echo "2) every service in services/ is in the expected list (it cannot come from the metrics):"
for d in services/*/; do
  s=$(basename "$d")
  grep -qE "labels: \{job: $s," "$rules" || { echo "  $s is missing from $rules"; exit 1; }
  echo "  $s listed"
done

echo
echo "3) it links to a runbook that exists in docs/runbooks:"
url=$(grep -oE 'runbook_url: *[^ ]+' "$rules" | sed 's/runbook_url: *//; s/"//g')
slug=$(basename "$url")
echo "  $url"
[[ -f "docs/runbooks/$slug.md" ]] || { echo "  no docs/runbooks/$slug.md"; exit 1; }
grep -q "ServiceDown" "docs/runbooks/$slug.md"
grep -q "$slug.md" docs/runbooks/index.md
grep -q "runbooks/$slug.md" mkdocs.yml
echo "  docs/runbooks/$slug.md exists, names the alert, and is in the index and the nav"

echo
echo "4) the promtool tests pass and cover firing and quiet:"
$promtool test rules "$tests"
firing=$(grep -c 'exp_labels' "$tests")
quiet=$(grep -c 'exp_alerts: \[\]' "$tests")
echo "  expectations that fire: $firing; that stay quiet: $quiet"
(( firing >= 1 && quiet >= 1 ))

echo
echo "5) the tests fail when the rule is wrong (window widened to 10m):"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir "$tmp/rules" "$tmp/tests"
sed 's/target_info\[3m\]/target_info[10m]/' "$rules" >"$tmp/rules/service-down.rules.yml"
cp "$tests" "$tmp/tests/service-down.test.yml"
if $promtool test rules "$tmp/tests/service-down.test.yml" >/dev/null 2>&1; then
  echo "  the tests still pass with a wrong window: they prove nothing"
  exit 1
fi
echo "  the tests fail, as they should"

echo
echo "6) the repository's alert check passes (runbook page exists, no or vector(0)):"
make --no-print-directory alerts-check
