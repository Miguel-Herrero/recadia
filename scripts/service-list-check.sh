#!/usr/bin/env bash
# Fails when a directory in services/ is missing from the expected-services list of the
# ServiceDown alert. The list cannot come from the metrics, so this keeps it from drifting.
set -euo pipefail
rules=${1:-platform/alerts/rules/service-down.rules.yml}
for d in services/*/; do
  s=$(basename "$d")
  grep -qE "labels: \{job: $s," "$rules" || { echo "service-list-check: $s is missing from $rules (add it to the expected list)"; exit 1; }
done
echo "service-list-check: every service in services/ is on the expected list"
