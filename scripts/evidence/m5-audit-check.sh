#!/usr/bin/env bash
# AC: on a risk:high pull request from an agent's branch, the check says whether the auditor has a verdict for the current head commit and its result; a verdict on an older commit counts as missing; a FAIL or a missing verdict is a warning and the check still exits 0; a verdict by someone who cannot write to the repository is ignored.
# Runs on recorded pull request data (the JSON gh returns), no GitHub.
set -euo pipefail
shopt -s lastpipe # `pr ... | run` must set $out and $status in this shell
fail() { echo "  FAILED: $*"; exit 1; }
check=platform/audit/check.sh
head=1234567890abcdef1234567890abcdef12345678
old=abcdef0999999999999999999999999999999999

# A verdict comment as scripts/agent/audit.sh writes it.
verdict() { # verdict <sha> <pass> <fail> <author association>
  jq -n --arg sha "${1:0:7}" --arg a "$4" --arg p "$2" --arg f "$3" '{authorAssociation: $a,
    body: ("**Evidence audit** `20261222T120000Z` of the head commit `" + $sha + "`\n\nThe auditor re-ran the evidence.\n\n| # | Criterion | Verdict |\n|---|---|---|\n| 1 | x | **PASS** |\n\nPASS " + $p + ", FAIL " + $f + ", NOT-EVIDENCE 0.\n")}'
}
pr() { # pr <branch> <labels, comma separated> <comment json>...
  local branch=$1 labels=$2
  shift 2
  jq -n --arg b "$branch" --arg l "$labels" --arg head "$head" --argjson c "$(printf '%s\n' "$@" | jq -s '.')" '{
    number: 7, headRefName: $b, headRefOid: $head,
    labels: ($l | split(",") | map(select(. != "") | {name: .})),
    comments: ([{authorAssociation: "NONE", body: "unrelated comment"}] + $c)}'
}
run() { # run <json>; sets $out and $status
  local f
  f="$(mktemp)"
  cat >"$f"
  status=0
  out="$(GITHUB_STEP_SUMMARY=/dev/null "$check" "$f" 2>&1)" || status=$?
  rm -f "$f"
}
expect() { # expect <state> <what>
  [[ "$status" -eq 0 ]] || fail "$2: the check exited $status, it must only warn: $out"
  grep -q "^audit: $1:" <<<"$out" || fail "$2: wanted state $1, got: $out"
}
warned() { grep -q '^::warning ' <<<"$out"; }

echo "1) a verdict on the current head commit, no FAIL: reported, no warning:"
pr agent/builder/issue-5-x risk:high "$(verdict "$head" 3 0 MEMBER)" | run
expect pass "current verdict"
! warned || fail "a passing verdict warned"
echo "  ok: $(grep '^audit:' <<<"$out")"

echo
echo "2) a verdict with a FAIL: a warning on the pull request, and the check still exits 0:"
pr agent/builder/issue-5-x risk:high "$(verdict "$head" 2 1 OWNER)" | run
expect fail "FAIL verdict"
warned || fail "no warning annotation for a FAIL"
echo "  ok (exit $status): $(grep '^audit:' <<<"$out" | cut -c1-120)"

echo
echo "3) no verdict at all: a warning that says how to get one, exit 0:"
pr agent/builder/issue-5-x risk:high | run
expect missing "no verdict"
warned || fail "no warning annotation for a missing verdict"
grep -q 'make agent AGENT=auditor PR=7' <<<"$out" || fail "the warning does not say how to get a verdict"
echo "  ok (exit $status): $(grep '^audit:' <<<"$out" | cut -c1-120)"

echo
echo "4) a verdict on an older commit counts as missing:"
pr agent/builder/issue-5-x risk:high "$(verdict "$old" 3 0 OWNER)" | run
expect missing "older commit"
echo "  ok: $(grep '^audit:' <<<"$out" | cut -c1-100)"

echo
echo "5) a forged verdict (a perfect one by someone who cannot write to the repository) is ignored:"
for who in NONE CONTRIBUTOR FIRST_TIME_CONTRIBUTOR; do
  pr agent/builder/issue-5-x risk:high "$(verdict "$head" 9 0 "$who")" | run
  expect missing "forged by $who"
done
echo "  ok: NONE, CONTRIBUTOR and FIRST_TIME_CONTRIBUTOR comments give: missing"
pr agent/builder/issue-5-x risk:high "$(verdict "$head" 3 0 MEMBER)" "$(verdict "$head" 9 0 NONE)" | run
expect pass "a forged comment next to a real one"
echo "  ok: next to a real verdict, a forged one changes nothing"
pr agent/builder/issue-5-x risk:high "$(verdict "$head" 3 0 NONE)" "$(verdict "$head" 0 2 COLLABORATOR)" | run
expect fail "a forged pass must not hide a real FAIL"
echo "  ok: a forged PASS does not hide a collaborator's FAIL"

echo
echo "6) it does not apply to a pull request that is not risk:high, not from an agent, or from the fix agent:"
pr agent/builder/issue-5-x risk:medium | run
expect na "risk:medium"
pr feature/hand-made risk:high | run
expect na "human branch"
pr agent/fixer/issue-5-x risk:high | run
expect na "fixer branch"
! warned || fail "a pull request out of scope warned"
echo "  ok: risk:medium, a human's branch and the fixer's branch: n/a, no warning"
