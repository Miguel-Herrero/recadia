#!/usr/bin/env bash
# Says whether the auditor checked the current head commit of a pull request.
# Usage: platform/audit/verdict.sh <pull-request.json>      (or the JSON on stdin)
# Input: {number, headRefName, headRefOid, labels: [{name}], comments: [{authorAssociation, body}]},
#        what `gh pr view --json number,headRefName,headRefOid,labels,comments` returns.
# Output: one line, "<state><TAB><text>", state being
#   na       the check does not apply (not risk:high, or not an agent's branch, or the fix agent's)
#   missing  no usable verdict for the current head commit
#   pass     a verdict with no FAIL
#   fail     a verdict with at least one FAIL
# It always exits 0 for a readable input: it only reports, it never blocks (the auditor is advice).
#
# What counts as a verdict: a comment that starts with the line the auditor's runner writes
# ("**Evidence audit** `<run>` of the head commit `<7 characters>`"), whose commit is the pull
# request's current head, and whose author can write to the repository (authorAssociation OWNER,
# MEMBER or COLLABORATOR). The repository is public: anyone else can write the same words, and
# they count for nothing. A verdict on an older commit counts as missing. The latest one wins.
# Pull requests of the fix agent (agent/fixer/...) are out of scope: they have no acceptance criteria.
set -euo pipefail
input="${1:--}"
[[ "$input" == - ]] && input=/dev/stdin

jq -r '
  (.headRefOid[0:7]) as $head7
  | ([.labels[]?.name] | index("risk:high") != null) as $high
  | (.headRefName | startswith("agent/") and (startswith("agent/fixer/") | not)) as $agent
  | if ($high and $agent) | not then "na\tnot a risk:high pull request from an agent (builder) branch"
    else
      [ .comments[]?
        | select(.authorAssociation == "OWNER" or .authorAssociation == "MEMBER" or .authorAssociation == "COLLABORATOR")
        | select(.body | test("^\\*\\*Evidence audit\\*\\* `[^`]+` of the head commit `" + $head7 + "`"))
        | (.body | capture("PASS (?<pass>[0-9]+), FAIL (?<fail>[0-9]+), NOT-EVIDENCE (?<ne>[0-9]+)\\.")?) ] as $v
      | ($v | map(select(. != null)) | last) as $r
      | if $r == null then
          "missing\tno auditor verdict for the head commit \($head7): run `make agent AGENT=auditor PR=\(.number)` on a laptop before merging"
        elif ($r.fail | tonumber) > 0 then
          "fail\tthe auditor found \($r.fail) failing criteria on the head commit \($head7) (PASS \($r.pass), FAIL \($r.fail), NOT-EVIDENCE \($r.ne)): read its comment before merging"
        else
          "pass\tthe auditor checked the head commit \($head7): PASS \($r.pass), FAIL 0, NOT-EVIDENCE \($r.ne)"
        end
    end' "$input"
