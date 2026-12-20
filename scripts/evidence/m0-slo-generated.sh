#!/usr/bin/env bash
# AC: one example SLO, the template's HTTP availability, is generated with Sloth
# from a spec, and the committed rules match what Sloth generates.
set -euo pipefail
make --no-print-directory "$PWD/bin/sloth-v0.16.0" >/dev/null
sloth="$PWD/bin/sloth-v0.16.0"
spec=platform/alerts/slo/template.sloth.yml
rules=platform/alerts/rules/template-slo.rules.yml

echo "1) the spec:"
grep -E '^\s+(- name|objective|description):' "$spec"
echo
echo "2) regenerating with sloth $($sloth version) gives the committed file:"
tmp=$(mktemp)
trap 'rm -f "$tmp"' EXIT
$sloth generate -i "$spec" -o "$tmp" 2>/dev/null
diff -u "$rules" "$tmp" && echo "  identical: $rules"
echo
echo "3) what it contains:"
echo "  recording rules: $(grep -c '^  - record:' "$rules")"
grep -E '^  - alert:|^      severity:' "$rules" | paste - - | sed 's/^/  /'
echo
echo "4) its burn-rate alerts are covered by promtool tests:"
grep -l template-slo.rules.yml platform/alerts/tests/*.test.yml | sed 's/^/  /'
