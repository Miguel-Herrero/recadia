#!/usr/bin/env bash
# evidence-runs-in: images
# AC: the vulnerability gate passes our image and fails an image with fixable
# critical vulnerabilities. Needs TARGET (the image this job built).
set -euo pipefail
: "${TARGET:?}"
# Alpine 3.10.0 (2019), pinned by digest: known critical vulnerabilities with fixes.
vulnerable="alpine:3.10.0@sha256:ca1c944a4f8486a153024d9965aafbe24f5723c1d5c02f4964c045a16d19dc54"

echo "1) our image passes:"
scripts/trivy-gate.sh "$TARGET" 2>&1 | grep -vE 'INFO|WARN'

echo
echo "2) a 2019 Alpine image must fail:"
if out=$(scripts/trivy-gate.sh "$vulnerable" 2>&1); then
  echo "unexpected: the gate passed a vulnerable image"
  exit 1
fi
grep -E 'Total:|CRITICAL' <<<"$out" | head -5
echo "gate failed as expected"
