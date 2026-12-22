#!/usr/bin/env bash
# AC: one command (make audit-pending) audits every open pull request that needs it, and only those: risk:high pull requests from an agent's branch with no verdict for the head commit; the stubbed harness records which ones; one audit that fails does not stop the rest.
# Uses the gh stub and a recording stand-in for the auditor: no GitHub, no model.
# Case 5 also runs the real audit.sh, with the fake runner, in the throwaway repository of sandbox.sh.
source scripts/agent/testdata/sandbox.sh
# shellcheck source=scripts/agent/lib.sh
source scripts/agent/lib.sh
fail() { echo "  FAILED: $*"; exit 1; }
tmp="$sandbox/t"
mkdir -p "$tmp"

sha() { printf '%s%s' "$1" "0000000000000000000000000000000000000" | cut -c1-40; }
verdict() { # verdict <sha> <author association>
  jq -n --arg a "$2" --arg head "$(audit_head_line 20261222T120000Z "${1:0:7}")" --arg counts "$(audit_counts_line 2 0 0)" \
    '{authorAssociation: $a, body: ($head + "\n\n" + $counts + "\n")}'
}
pr() { # pr <number> <branch> <labels> <head sha> <comments json array>
  jq -n --argjson n "$1" --arg b "$2" --arg l "$3" --arg h "$4" --argjson c "$5" '{
    number: $n, headRefName: $b, headRefOid: $h, labels: ($l | split(",") | map(select(. != "") | {name: .})), comments: $c}'
}
{
  # 11: needs it, no verdict at all
  pr 11 agent/builder/issue-1-a risk:high "$(sha aaaaaaa)" '[]'
  # 12: has a verdict for its head commit
  pr 12 agent/builder/issue-2-b risk:high "$(sha bbbbbbb)" "[$(verdict "$(sha bbbbbbb)" MEMBER)]"
  # 13: only a verdict on an older commit
  pr 13 agent/builder/issue-3-c risk:high "$(sha ccccccc)" "[$(verdict "$(sha 1111111)" OWNER)]"
  # 14: a perfect verdict by a stranger: forged
  pr 14 agent/builder/issue-4-d risk:high "$(sha ddddddd)" "[$(verdict "$(sha ddddddd)" NONE)]"
  # 15: risk:medium
  pr 15 agent/builder/issue-5-e risk:medium "$(sha eeeeeee)" '[]'
  # 16: a person's branch
  pr 16 feature/by-hand risk:high "$(sha fffffff)" '[]'
  # 17: the fix agent's
  pr 17 agent/fixer/issue-6-g risk:high "$(sha 9999999)" '[]'
} | jq -s '.' >"$tmp/prs.json"
export GH_STUB_PR_LIST_FILE="$tmp/prs.json"

cat >"$tmp/audit-stub.sh" <<'EOF'
#!/usr/bin/env bash
echo "$1" >>"$AUDIT_STUB_LOG"
[[ "$1" != "${AUDIT_STUB_FAIL:-}" ]]
EOF
chmod +x "$tmp/audit-stub.sh"
export AUDIT_PENDING_AUDIT="$tmp/audit-stub.sh" AUDIT_STUB_LOG="$tmp/audited"
: >"$AUDIT_STUB_LOG"

echo "1) --list names the pull requests that need an audit and runs nothing:"
out="$(scripts/agent/audit-pending.sh --list)"
echo "$out" | sed 's/^/  /'
grep -qx 'audit-pending: 3 to audit: 11 13 14' <<<"$out" || fail "wanted 3 to audit: 11 13 14"
[[ ! -s "$AUDIT_STUB_LOG" ]] || fail "--list ran an audit"

echo
echo "2) make audit-pending audits exactly those, and no other:"
out="$(make --no-print-directory audit-pending)"
echo "$out" | sed 's/^/  /'
[[ "$(paste -sd' ' "$AUDIT_STUB_LOG")" == "11 13 14" ]] || fail "audited: $(paste -sd' ' "$AUDIT_STUB_LOG")"
grep -q 'audit-pending: done' <<<"$out" || fail "did not finish"

echo
echo "3) an audit that stops does not stop the rest; the command says which had no verdict and exits 1:"
: >"$AUDIT_STUB_LOG"
status=0
out="$(AUDIT_STUB_FAIL=11 scripts/agent/audit-pending.sh)" || status=$?
echo "$out" | sed 's/^/  /'
[[ "$status" -eq 1 ]] || fail "exit $status, want 1"
[[ "$(paste -sd' ' "$AUDIT_STUB_LOG")" == "11 13 14" ]] || fail "the rest were not audited"
grep -q 'no verdict for: 11' <<<"$out" || fail "does not name the failed one"

echo
echo "4) when none needs it, it says so and runs nothing:"
jq '[.[] | select(.number == 12 or .number == 15)]' "$tmp/prs.json" >"$tmp/none.json"
: >"$AUDIT_STUB_LOG"
out="$(GH_STUB_PR_LIST_FILE="$tmp/none.json" scripts/agent/audit-pending.sh)"
echo "  $out"
grep -q 'no open pull request needs an audit' <<<"$out" || fail "wrong message"
[[ ! -s "$AUDIT_STUB_LOG" ]] || fail "an audit ran"

echo
echo "5) the real audit.sh (fake runner) posts a comment that the check reads as a verdict for that commit:"
unset GH_STUB_PR_LIST_FILE AUDIT_PENDING_AUDIT
# An issue of its own whose two criteria both hold, so the verdict is a pass.
mkdir -p "$tmp/issues"
jq -n '{number: 120, title: "Fixture issue 120", state: "OPEN", url: "https://example.invalid/issues/120",
  body: "### In plain words\nA fixture.\n\nfake-mode: audit\nfake-verdicts: PASS PASS\n\n### Acceptance criteria\n- [ ] One holds.\n      Evidence: `make evidence AC=fixture-one`\n- [ ] Two holds.\n      Evidence: `make evidence AC=fixture-one`\n"}' >"$tmp/issues/120.json"
export GH_STUB_ISSUES_DIR="$tmp/issues" GH_STUB_PR_HEAD=feature/audited GH_STUB_PR_ISSUE=120
git -C "$work" switch --quiet -c feature/audited
echo "the change" >"$work/change.txt"
git -C "$work" add change.txt
git -C "$work" commit --quiet -m "feat: the change"
git -C "$work" push --quiet origin feature/audited
git -C "$work" switch --quiet main
run_audit 900
[[ "$status" -eq 0 ]] || { echo "$out"; fail "audit.sh exited $status"; }
head="$(git -C "$work" rev-parse origin/feature/audited)"
comment_json="$(jq -n --rawfile body "$GH_STUB_DIR/pr-comment.md" '{authorAssociation: "MEMBER", body: $body}')"
read_with() { # read_with <head commit> <author association>: what verdict.sh makes of the posted comment
  jq -n --arg h "$1" --arg a "$2" --argjson c "$comment_json" '{number: 900, headRefName: "agent/builder/issue-120-x", headRefOid: $h,
    labels: [{name: "risk:high"}], comments: [($c + {authorAssociation: $a})]}' | platform/audit/verdict.sh
}
line="$(read_with "$head" MEMBER)"
echo "  $line" | cut -c1-110
[[ "${line%%$'\t'*}" == pass ]] || fail "the check does not read the real comment as a pass for the head commit"
[[ "$(read_with "$(sha 0000000)" MEMBER | cut -f1)" == missing ]] || fail "the real comment counts for another commit"
[[ "$(read_with "$head" NONE | cut -f1)" == missing ]] || fail "the real comment counts from a stranger"
echo "  ok: pass for that commit; missing for another commit; missing if a stranger had posted it"
