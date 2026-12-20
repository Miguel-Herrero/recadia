#!/usr/bin/env bash
# AC: make agent ISSUE=<n> PR=<n> continues the agent's own open pull request:
# the agent gets the failing checks and reviewers' comments, its commits go on
# top of the same branch, and the description is replaced, not a new PR opened.
# Also: an agent cannot accept its own unverified items; the runner turns its
# "→ accepted" into a proposal for the reviewer.
source scripts/agent/testdata/sandbox.sh
fail() { echo "  FAILED: $*"; exit 1; }
run_agent 104
[[ "$status" -eq 0 ]] || { echo "$out"; fail "first run: exit $status"; }
head="$(git -C "$sandbox/origin.git" for-each-ref --format='%(refname:short)' 'refs/heads/agent/builder/issue-104-*')"
first="$(git -C "$sandbox/origin.git" rev-parse "$head")"
echo "1) the first run opened a PR from $head (${first:0:7})"

echo
echo "2) continuing it with PR=900, with a failing check and a reviewer comment:"
sleep 1 # run ids have one-second resolution
export GH_STUB_PR_HEAD="$head" GH_STUB_FAILED_RUN="7001 observability"
status=0; out="$(cd "$work" && PR=900 scripts/agent/run.sh 104 2>&1)" || status=$?
[[ "$status" -eq 0 ]] || { echo "$out"; fail "exit $status"; }
seen="$(ls "$work"/.agent-runs/*-issue-104/seen-prompt.md)"
grep -q 'FAIL: m0-dashboard-provisioned' "$seen" || fail "the failing log did not reach the agent"
grep -q 'reviewer: Please also cover the empty case.' "$seen" || fail "the reviewer comment did not reach the agent"
! grep -q 'Agent run' "$seen" || fail "the runner's own record reached the agent"
echo "  ok: the agent saw the failing check's log and the reviewer's comment (not the runner's records)"
[[ "$(git -C "$sandbox/origin.git" rev-parse "$head~1")" == "$first" ]] || fail "the fix is not on top of the PR's branch"
git -C "$sandbox/origin.git" log --format='  ok: on top of the same branch: %s' -1 "$head"
[[ "$(grep -c 'pr create' "$GH_STUB_DIR/calls")" -eq 1 ]] || fail "a second PR was opened"
grep -q '^gh pr edit 900 ' "$GH_STUB_DIR/calls" || fail "the description was not replaced"
grep -q 'Second version' "$GH_STUB_DIR/pr-edit-body.md" || fail "wrong description"
echo "  ok: no new PR; the description of #900 was replaced"

echo
echo "3) the agent wrote '→ accepted'; the runner turned it into a proposal:"
grep -F -- '- The alert never ran' "$GH_STUB_DIR/pr-edit-body.md" | sed 's/^/  /'
grep -q '→ needs a decision (the agent proposes: accepted)' "$GH_STUB_DIR/pr-edit-body.md" || fail "accepted was kept"
if scripts/not-verified-check.sh "$GH_STUB_DIR/pr-edit-body.md" >"$sandbox/nv.txt"; then fail "the check passed"; fi
sed 's/^/  /' "$sandbox/nv.txt"
echo "  ok: the check leaves it for the reviewer"
