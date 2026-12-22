#!/usr/bin/env bash
# The CI check of .github/workflows/audit-check.yml: says on a pull request whether the auditor
# checked its current head commit. It only warns: it exits 0 whatever the verdict.
# Usage: platform/audit/check.sh <pull-request.json>     (the JSON of verdict.sh)
# Writes the result to the job summary and, for a missing verdict or a FAIL, a ::warning::
# annotation, which GitHub shows on the pull request's checks.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
line="$("$here/verdict.sh" "${1:?usage: check.sh <pull-request.json>}")"
state="${line%%$'\t'*}"
text="${line#*$'\t'}"

echo "audit: $state: $text"
if [[ -n "${GITHUB_STEP_SUMMARY:-}" ]]; then
  printf '### Auditor verdict: %s\n\n%s\n\nThis check only warns; it never blocks the merge.\n' "$state" "$text" >>"$GITHUB_STEP_SUMMARY"
fi
case "$state" in
  missing | fail) echo "::warning title=Auditor ($state)::$text" ;;
esac
exit 0
