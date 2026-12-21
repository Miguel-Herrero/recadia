#!/usr/bin/env bash
# AC: risk classification runs on pull_request with a read-only token and hands its result on as an artifact; a separate workflow_run workflow holds the label permission, never checks out code, and validates the label and the pull request number; no workflow uses pull_request_target.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"
cls=.github/workflows/risk.yml
lab=.github/workflows/risk-label.yml
fail=0
ok() { echo "ok    $*"; }
bad() { echo "FAIL  $*"; fail=1; }
has() { grep -Eq -- "$2" "$1"; } # has <file> <regex>

echo "1) no workflow uses pull_request_target (comments excluded):"
if grep -Ev '^[[:space:]]*#' .github/workflows/*.yml | grep -q 'pull_request_target'; then
  bad "a workflow still mentions pull_request_target"
else
  ok "none"
fi

echo "2) the classifying workflow: pull_request, read-only, uploads an artifact, no write permission:"
has "$cls" '^  pull_request:' && ok "triggers on pull_request" || bad "$cls does not trigger on pull_request"
has "$cls" 'upload-artifact' && ok "uploads the result as an artifact" || bad "$cls does not upload an artifact"
if grep -Eq ': *write' "$cls"; then bad "$cls asks for a write permission"; else ok "no write permission"; fi
if grep -Eq 'gh pr edit|GH_TOKEN' "$cls"; then bad "$cls labels or uses a token"; else ok "does not label"; fi

echo "3) the labelling workflow: workflow_run, label permission, never checks out or runs the PR's code:"
has "$lab" '^  workflow_run:' && ok "triggers on workflow_run" || bad "$lab does not trigger on workflow_run"
has "$lab" 'pull-requests: write' && ok "has the permission to label" || bad "$lab lacks pull-requests: write"
if grep -Eq 'actions/checkout|git (checkout|fetch|clone)|refs/pull' "$lab"; then
  bad "$lab checks out or fetches code"
else
  ok "no checkout, fetch or clone"
fi
if grep -Eq 'github\.event\.workflow_run\.(head_branch|display_title|pull_requests)|github\.head_ref' "$lab"; then
  bad "$lab uses an attacker-controlled field"
else
  ok "no attacker-controlled field is used"
fi

echo "4) the labelling workflow validates what it accepts:"
for tier in risk:low risk:medium risk:high; do
  has "$lab" "$tier" && ok "accepts $tier" || bad "$lab does not name $tier"
done
has "$lab" '\^\[1-9\]\[0-9\]' && ok "pull request number must be digits" || bad "$lab does not check the number"
has "$lab" 'headRefOid' && ok "number must belong to the run's head commit" || bad "$lab does not tie the number to the run"

echo "5) the label check rejects bad input (the allow-list below, checked to be the one in the workflow):"
allow='case "$1" in risk:low | risk:medium | risk:high) exit 0 ;; *) exit 1 ;; esac'
for good in risk:low risk:medium risk:high; do
  bash -c "$allow" _ "$good" && ok "accepts $good" || bad "rejected $good"
done
for evil in 'risk:critical' 'bug' '' 'risk:low,bug' 'risk:low
bug'; do
  if bash -c "$allow" _ "$evil"; then bad "accepted '$evil'"; else ok "rejects '$(tr '\n' ' ' <<<"$evil")'"; fi
done
# The same case arms must be the ones in the workflow.
has "$lab" 'risk:low \| risk:medium \| risk:high\) ;;' && ok "workflow uses exactly that allow-list" || bad "allow-list in $lab differs"

exit $fail
