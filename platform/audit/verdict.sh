#!/usr/bin/env bash
# Says whether the auditor checked the current head commit of a pull request.
# Usage: platform/audit/verdict.sh <pull-request.json>      (or the JSON on stdin)
# Input: {number, headRefName, headRefOid, labels: [{name}], comments: [{authorAssociation, body}]},
#        what `gh pr view --json number,headRefName,headRefOid,labels,comments` returns.
# Output: one line, "<state><TAB><title><TAB><text>", state being
#   na       the check does not apply (not risk:high, or not an agent's branch, or the fix agent's)
#   missing  no usable verdict for the current head commit
#   pass     a verdict with no FAIL
#   fail     a verdict with at least one FAIL
# The title is the short result ("PASS 4, FAIL 1, NOT-EVIDENCE 0", "No auditor verdict for <sha>").
# It always exits 0 for a readable input: it only reports, it never blocks (the auditor is advice).
#
# What counts as a verdict: a comment that starts with the line the auditor's runner writes
# (audit_head_line in scripts/agent/lib.sh), whose commit is the pull request's current head, that has
# the counts line (audit_counts_line) on a line of its own, and whose author can write to the
# repository (authorAssociation OWNER, MEMBER or COLLABORATOR). The repository is public: anyone else
# can write the same words, and they count for nothing. A verdict on an older commit counts as
# missing. The latest one wins.
# Pull requests of the fix agent (agent/fixer/...) are out of scope: they have no acceptance criteria.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source=scripts/agent/lib.sh
source "$here/../../scripts/agent/lib.sh"
input="${1:--}"
[[ "$input" == - ]] && input=/dev/stdin
pr="$(cat "$input")"

head7="$(jq -r '.headRefOid[0:7]' <<<"$pr")"
number="$(jq -r '.number' <<<"$pr")"
applies="$(jq -r '([.labels[]?.name] | index("risk:high") != null)
  and (.headRefName | startswith("agent/") and (startswith("agent/fixer/") | not))' <<<"$pr")"
if [[ "$applies" != true ]]; then
  printf 'na\tNot applicable\tnot a risk:high pull request from an agent (builder) branch\n'
  exit 0
fi

pass="" fail="" ne="" found=0
while IFS= read -r line; do
  parsed="$(jq -r . <<<"$line" | audit_parse_verdict)"
  [[ -n "$parsed" ]] || continue
  IFS=$'\t' read -r sha p f n <<<"$parsed"
  [[ "$sha" == "$head7" ]] || continue
  pass=$p fail=$f ne=$n found=1
done < <(jq -c '.comments[]?
  | select(.authorAssociation == "OWNER" or .authorAssociation == "MEMBER" or .authorAssociation == "COLLABORATOR")
  | .body' <<<"$pr")

if [[ "$found" -eq 0 ]]; then
  printf 'missing\tNo auditor verdict for %s\tno auditor verdict for the head commit %s: run `make agent AGENT=auditor PR=%s` on a laptop before merging\n' "$head7" "$head7" "$number"
else
  counts="$(audit_counts_line "$pass" "$fail" "$ne")"
  counts="${counts%.}"
  if [[ "$fail" -gt 0 ]]; then
    printf 'fail\t%s\tthe auditor found %s failing criteria on the head commit %s (%s): read its comment before merging\n' "$counts" "$fail" "$head7" "$counts"
  else
    printf 'pass\t%s\tthe auditor checked the head commit %s: %s\n' "$counts" "$head7" "$counts"
  fi
fi
