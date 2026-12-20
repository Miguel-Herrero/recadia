#!/usr/bin/env bash
# AC: a scheduled workflow flags open issues missing a built-by:* label.
# The check is scripts/issues-missing-built-by.sh; the workflow
# (.github/workflows/issue-labels.yml) runs it daily and labels what it finds.
set -euo pipefail
echo "1) on a fixture, only the issues without built-by:* are flagged (a bot's issue is not):"
got=$(scripts/issues-missing-built-by.sh <scripts/evidence/testdata/issues.json)
sed 's/^/  #/' <<<"$got"
[[ "$(cut -f1 <<<"$got" | tr '\n' ' ')" == "3 4 " ]] || { echo "unexpected: want #3 and #4"; exit 1; }

echo
echo "2) the workflow runs on a schedule and can be run by hand:"
grep -A1 -E '^  (schedule|workflow_dispatch):' .github/workflows/issue-labels.yml | grep -v '^--' | sed 's/^/  /'

echo
echo "3) open issues in this repository right now:"
if gh auth status >/dev/null 2>&1 && repo=$(gh repo view --json nameWithOwner -q .nameWithOwner 2>/dev/null); then
  missing=$(gh issue list --repo "$repo" --state open --limit 500 --json number,title,labels,author | scripts/issues-missing-built-by.sh)
  if [[ -z "$missing" ]]; then echo "  every open issue in $repo has a built-by:* label"; else sed 's/^/  missing: #/' <<<"$missing"; fi
else
  echo "  skipped: gh is not authenticated here"
fi
