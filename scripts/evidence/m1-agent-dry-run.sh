#!/usr/bin/env bash
# AC: a run works in a fresh worktree from main, never the caller's checkout,
# and opens a draft PR that closes the issue, carries the issue's evidence lines
# and has no AI attribution; a run that stops comments on the issue instead.
# With BASE, a run starts from that branch and its draft PR targets it.
# The Claude Code adapter keeps the description when a short note follows it.
# Uses a throwaway repository, a gh stub and a runner with no model.
source scripts/agent/testdata/sandbox.sh
fail() { echo "  FAILED: $*"; exit 1; }

head_before="$(git -C "$work" rev-parse HEAD)"; branch_before="$(git -C "$work" branch --show-current)"
echo "1) an agent that finishes (fixture issue 101):"
run_agent 101
[[ "$status" -eq 0 ]] || { echo "$out"; fail "exit $status"; }
run_dir="$(ls -d "$work"/.agent-runs/*-issue-101)"
echo "  worktree: $(sed -n 's|^worktree: .*/\.worktrees/|.worktrees/|p' "$run_dir/probe.txt")"
[[ "$(git -C "$work" rev-parse HEAD)" == "$head_before" && "$(git -C "$work" branch --show-current)" == "$branch_before" ]] ||
  fail "the caller's checkout moved"
[[ -z "$(git -C "$work" status --porcelain)" ]] || fail "the caller's checkout has changes"
echo "  ok: the caller's checkout did not move (still $branch_before at ${head_before:0:7}) and is clean"
pushed="$(git -C "$sandbox/origin.git" for-each-ref --format='%(refname:short)' refs/heads/agent/)"
[[ "$pushed" == agent/builder/issue-101-* ]] || fail "no agent branch on origin"
git -C "$sandbox/origin.git" log --format='  commit on it: %s' -1 "$pushed"
grep -q -- 'pr create --draft --base main --head agent/builder/issue-101-' "$GH_STUB_DIR/calls" || fail "no draft PR"
echo "  ok: $(grep 'pr create' "$GH_STUB_DIR/calls" | cut -d' ' -f1-8)"
grep -q '^Closes #101$' "$GH_STUB_DIR/pr-body.md" || fail "the PR does not close the issue"
grep -qF 'make evidence AC=fixture-one' "$GH_STUB_DIR/pr-body.md" && grep -qF 'make evidence AC=fixture-two' "$GH_STUB_DIR/pr-body.md" ||
  fail "the PR lacks an evidence line"
! grep -Eiq 'co-authored-by|generated with' "$GH_STUB_DIR/pr-body.md" || fail "attribution in the PR"
echo "  ok: it closes #101 and lists both evidence lines (the one the agent left out was added):"
sed 's/^/    | /' "$GH_STUB_DIR/pr-body.md"
[[ ! -d "$(sed -n 's/^worktree: //p' "$run_dir/probe.txt")" ]] || fail "the worktree was left behind"
echo "  ok: its worktree was removed"

echo
echo "2) an agent that stops (fixture issue 102):"
run_agent 102
[[ "$status" -eq 4 ]] || { echo "$out"; fail "exit $status, want 4"; }
grep -q 'stopped without opening a pull request: the issue does not say which city' "$GH_STUB_DIR/issue-comment.md" || fail "no stop comment"
[[ "$(grep -c 'pr create' "$GH_STUB_DIR/calls")" -eq 1 ]] || fail "a PR was opened"
echo "  ok: exit 4, no PR, and the issue got: $(head -1 "$GH_STUB_DIR/issue-comment.md")"

echo
echo "3) commits with AI attribution are not pushed (fixture issue 103):"
run_agent 103
[[ "$status" -eq 4 ]] || { echo "$out"; fail "exit $status, want 4"; }
grep -q 'carries AI attribution' "$GH_STUB_DIR/issue-comment.md" || fail "attribution was not caught"
[[ "$(git -C "$sandbox/origin.git" for-each-ref refs/heads/agent/builder/ | grep -c issue-103 || true)" -eq 0 ]] || fail "it was pushed"
echo "  ok: exit 4, nothing pushed: $(head -1 "$GH_STUB_DIR/issue-comment.md")"

echo
echo "4) with BASE, the run stacks on an unmerged branch (fixture issue 101):"
git -C "$work" switch --quiet -c dep/issue-100
git -C "$work" commit --quiet --allow-empty -m "feat: the dependency"
dep_sha="$(git -C "$work" rev-parse HEAD)"
git -C "$work" push --quiet origin dep/issue-100
git -C "$work" switch --quiet main
sleep 1 # run ids have one-second resolution, and step 1 also ran issue 101
BASE=dep/issue-100 run_agent 101
[[ "$status" -eq 0 ]] || { echo "$out"; fail "exit $status"; }
stacked="$(sed -n 's/.*pr create --draft --base dep\/issue-100 --head \([^ ]*\).*/\1/p' "$GH_STUB_DIR/calls")"
[[ -n "$stacked" ]] || fail "the PR does not target the base branch"
git -C "$sandbox/origin.git" merge-base --is-ancestor "$dep_sha" "$stacked" || fail "the run did not start from the base branch"
echo "  ok: $stacked contains ${dep_sha:0:7} and $(grep -- "--base dep/issue-100" "$GH_STUB_DIR/calls" | cut -d' ' -f1-8)"
PR=104 BASE=dep/issue-100 run_agent 104
[[ "$status" -eq 2 ]] || { echo "$out"; fail "PR with BASE: exit $status, want 2"; }
echo "  ok: BASE with PR is refused (exit 2): $out"

echo
echo "5) the Claude Code adapter takes the description, not a note sent after it:"
final_of() { jq -rs -f agents/runners/claude-code-final.jq "scripts/agent/testdata/transcripts/$1.jsonl"; }
[[ "$(final_of note-after-description)" == $'## What and why\nThe full description.' ]] || fail "the note replaced the description"
echo "  ok: a closing note after the description: $(final_of note-after-description | tail -1)"
[[ "$(final_of description-last)" == *"The final description."* ]] || fail "the last description was not used"
echo "  ok: the last message is a description: $(final_of description-last | tail -1)"
[[ "$(final_of stopped)" == STOPPED:* ]] || fail "a stop was replaced by a draft"
echo "  ok: a stop stays a stop: $(final_of stopped)"

