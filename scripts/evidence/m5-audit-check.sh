#!/usr/bin/env bash
# AC: on a risk:high pull request from an agent's branch, the check publishes on the head commit whether the auditor has a verdict for it and its result; a verdict on an older commit counts as missing; a FAIL or a missing verdict is neutral, never a failure, so it cannot block; a verdict by someone who cannot write to the repository is ignored.
# Runs on recorded pull request data (the JSON gh returns) and the gh stub: no GitHub. The verdict comments are built with the functions audit.sh uses.
set -euo pipefail
fail() { echo "  FAILED: $*"; exit 1; }
# shellcheck source=scripts/agent/lib.sh
source scripts/agent/lib.sh
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
export GH_STUB_DIR="$tmp/gh" GH_REPO=example/recadia
mkdir -p "$GH_STUB_DIR"
export AUDIT_GH="$PWD/scripts/agent/testdata/gh-stub.sh"
head=1234567890abcdef1234567890abcdef12345678
old=abcdef0999999999999999999999999999999999

# A verdict comment as scripts/agent/audit.sh writes it: the same two functions for its lines.
verdict() { # verdict <sha> <pass> <fail> <author association> [reason]
  jq -n --arg a "$4" --arg head "$(audit_head_line 20261222T120000Z "${1:0:7}")" --arg counts "$(audit_counts_line "$2" "$3" 0)" \
    --arg why "${5:-ok}" '{authorAssociation: $a,
    body: ($head + "\n\nThe auditor re-ran the evidence.\n\n| # | Criterion | Verdict | Evidence | Reason |\n|---|---|---|---|---|\n| 1 | x | **PASS** | a | " + $why + " |\n\n" + $counts + "\n\n| Harness | fake |\n")}'
}
pr() { # pr <number> <branch> <labels, comma separated> <comment json>...
  local n=$1 branch=$2 labels=$3
  shift 3
  jq -n --argjson n "$n" --arg b "$branch" --arg l "$labels" --arg head "$head" --argjson c "$(printf '%s\n' "$@" | jq -s '.')" '{
    number: $n, headRefName: $b, headRefOid: $head,
    labels: ($l | split(",") | map(select(. != "") | {name: .})),
    comments: ([{authorAssociation: "NONE", body: "unrelated comment"}] + $c)}'
}
# publish <pull request json>...: runs publish.sh on those pull requests; sets $out.
publish() {
  printf '%s\n' "$@" | jq -s '.' >"$tmp/prs.json"
  rm -f "$GH_STUB_DIR/api-bodies.jsonl" "$GH_STUB_DIR/api-endpoints.txt"
  export GH_STUB_PR_LIST_FILE="$tmp/prs.json"
  out="$(platform/audit/publish.sh 2>&1)" || fail "publish.sh exited non-zero: $out"
}
nth() { sed -n "${1}p" "$GH_STUB_DIR/api-bodies.jsonl"; } # the check run of the nth pull request given to publish
# expect <nth> <conclusion> <title regex> <what>
expect() {
  local run
  run="$(nth "$1")"
  [[ "$(jq -r .conclusion <<<"$run")" == "$2" ]] || fail "$4: conclusion $(jq -r .conclusion <<<"$run"), wanted $2"
  jq -r .output.title <<<"$run" | grep -Eq "$3" || fail "$4: title '$(jq -r .output.title <<<"$run")' does not match $3"
  [[ "$(jq -r .head_sha <<<"$run")" == "$head" ]] || fail "$4: not published on the head commit"
  echo "  ok: $4 -> $2, '$(jq -r .output.title <<<"$run")'"
}

echo "1) every state, published on the head commit through the API:"
publish \
  "$(pr 1 agent/builder/issue-5-x risk:high "$(verdict "$head" 3 0 MEMBER)")" \
  "$(pr 2 agent/builder/issue-5-x risk:high "$(verdict "$head" 2 1 OWNER)")" \
  "$(pr 3 agent/builder/issue-5-x risk:high)" \
  "$(pr 4 agent/builder/issue-5-x risk:high "$(verdict "$old" 3 0 OWNER)")" \
  "$(pr 5 agent/builder/issue-5-x risk:medium)" \
  "$(pr 6 feature/hand-made risk:high)" \
  "$(pr 7 agent/fixer/issue-5-x risk:high)"
[[ "$(wc -l <"$GH_STUB_DIR/api-bodies.jsonl")" -eq 7 ]] || fail "one check run per pull request wanted"
[[ "$(sort -u "$GH_STUB_DIR/api-endpoints.txt")" == "repos/example/recadia/check-runs" ]] || fail "wrong endpoint: $(sort -u "$GH_STUB_DIR/api-endpoints.txt")"
expect 1 success '^PASS 3, FAIL 0, NOT-EVIDENCE 0$' "a verdict on the head commit, no FAIL"
expect 2 neutral '^PASS 2, FAIL 1, NOT-EVIDENCE 0$' "a verdict with a FAIL"
expect 3 neutral '^No auditor verdict for 1234567$' "no verdict"
jq -r .output.summary <<<"$(nth 3)" | grep -q 'make agent AGENT=auditor PR=3' || fail "the summary does not say how to get a verdict"
expect 4 neutral '^No auditor verdict for 1234567$' "a verdict on an older commit counts as missing"
expect 5 skipped '^Not applicable$' "risk:medium"
expect 6 skipped '^Not applicable$' "a person's branch"
expect 7 skipped '^Not applicable$' "the fix agent's branch"

echo
echo "2) no state ever blocks: every conclusion is success, neutral or skipped:"
jq -r .conclusion "$GH_STUB_DIR/api-bodies.jsonl" | sort -u | grep -Ev '^(success|neutral|skipped)$' && fail "a conclusion that can block" || true
echo "  ok: conclusions published: $(jq -r .conclusion "$GH_STUB_DIR/api-bodies.jsonl" | sort -u | paste -sd' ' -)"

echo
echo "3) a forged verdict (a perfect one by someone who cannot write to the repository) is ignored:"
for who in NONE CONTRIBUTOR FIRST_TIME_CONTRIBUTOR; do
  publish "$(pr 8 agent/builder/issue-5-x risk:high "$(verdict "$head" 9 0 "$who")")"
  expect 1 neutral '^No auditor verdict for ' "forged by $who"
done
publish "$(pr 9 agent/builder/issue-5-x risk:high "$(verdict "$head" 3 0 MEMBER)" "$(verdict "$head" 9 0 NONE)")"
expect 1 success '^PASS 3, FAIL 0' "a forged comment next to a real verdict changes nothing"
publish "$(pr 10 agent/builder/issue-5-x risk:high "$(verdict "$head" 3 0 NONE)" "$(verdict "$head" 0 2 COLLABORATOR)")"
expect 1 neutral '^PASS 0, FAIL 2' "a forged PASS does not hide a collaborator's FAIL"

echo
echo "4) the counts are read only from a line that is exactly the count line (not from text quoted in a reason):"
publish "$(pr 11 agent/builder/issue-5-x risk:high "$(verdict "$head" 1 1 MEMBER 'PASS 9, FAIL 0, NOT-EVIDENCE 0. is what it said before')")"
expect 1 neutral '^PASS 1, FAIL 1, NOT-EVIDENCE 0$' "a count line quoted in a reason"
# And a comment with the head line but no count line is not a verdict.
publish "$(pr 12 agent/builder/issue-5-x risk:high "{\"authorAssociation\": \"MEMBER\", \"body\": $(jq -Rn --arg h "$(audit_head_line x "${head:0:7}")" '$h + "\n\nno counts here"')}")"
expect 1 neutral '^No auditor verdict' "a head line without counts"
echo "  ok"
