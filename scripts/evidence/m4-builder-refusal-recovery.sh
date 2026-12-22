#!/usr/bin/env bash
# AC: a refused call costs the agent one call, not the run. (1) the agent is told which call was
# refused, why and that the shell works; (2) the instructions say one command per call, and a stop
# that blames "Bash is denied" while only some shell calls were refused is not published: the run
# continues once; (3) a run stopped by refusals keeps its uncommitted diff in the stop comment.
# Uses a throwaway repository, a gh stub and a runner with no model.
source scripts/agent/testdata/sandbox.sh
fail() { echo "  FAILED: $*"; exit 1; }

echo "1) a recorded refusal is explained: which call, why, and that the shell still works:"
hint="$(jq -nc '["ls services/city-view/cmd/*; grep -rn foo .; sed -n 1,5p x", "python3 - <<EOF\nprint(1)\nEOF", "kubectl get pods", "ls *", "git status"]' | "$repo/scripts/agent/refusal-hint.sh")"
sed 's/^/    | /' <<<"$hint"
grep -qF 'ls services/city-view/cmd/*; grep -rn foo .; sed -n 1,5p x' <<<"$hint" || fail "the refused call is not named"
grep -qi 'chains several commands' <<<"$hint" || fail "no reason for the chained command"
grep -qi 'writes to a file through the shell' <<<"$hint" || fail "no reason for the heredoc"
grep -qi 'not on the allow list' <<<"$hint" || fail "no reason for a command that is not allowed"
grep -qi 'glob' <<<"$hint" || fail "no reason for a glob"
grep -qi 'shell itself is still available' <<<"$hint" || fail "it does not say the shell is still available"
echo "  ok"

echo
echo "2) the instructions ask for one command per call and an alternative before stopping:"
instr=agents/builder/instructions.md
grep -qi 'one command per call' "$repo/$instr" || fail "no 'one command per call'"
grep -qi 'Do not stop after one refusal' "$repo/$instr" || fail "no 'try an alternative before stopping'"
grep -qF 'Never write "Bash is denied"' "$repo/$instr" || fail "does not forbid 'Bash is denied' as a reason"
echo "  ok"

echo
echo "3) a stop that says \"Bash is denied\" after one refused call is not published; the run continues once:"
run_agent 114
[[ "$status" -eq 0 ]] || { echo "$out"; fail "exit $status, want 0 (a pull request)"; }
rd="$(ls -d "$work"/.agent-runs/*-issue-114)"
[[ -s "$rd/prompt-continued.md" ]] || fail "the run was not continued"
grep -qF 'ls services/city-view/cmd/*; grep -rn foo .' "$rd/prompt-continued.md" || fail "the continuation does not name the refused call"
grep -qi 'chains several commands' "$rd/prompt-continued.md" || fail "the continuation does not say why"
grep -qi 'shell itself is still available' "$rd/prompt-continued.md" || fail "the continuation does not say the shell works"
grep -q 'Finished after one refused call' "$GH_STUB_DIR/pr-body.md" || fail "the pull request is not the continued run's description"
! grep -q 'Bash is denied' "$GH_STUB_DIR/pr-body.md" || fail "the stop was published"
[[ "$(jq -r .outcome "$rd/record.json")" == pr ]] || fail "outcome is not pr"
echo "  ok: continued once, with the refused call named, and a pull request was opened"
sed 's/^/    | /' "$rd/prompt-continued.md" | tail -12

echo
echo "4) when every shell call was refused, it is a stop, and the stop keeps the uncommitted diff:"
sleep 1 # run ids have one-second resolution
rm -f "$GH_STUB_DIR/issue-comment.md"
run_agent 115
[[ "$status" -eq 4 ]] || { echo "$out"; fail "exit $status, want 4"; }
rd="$(ls -d "$work"/.agent-runs/*-issue-115)"
[[ ! -e "$rd/prompt-continued.md" ]] || fail "a run whose every shell call was refused was continued"
comment="$GH_STUB_DIR/issue-comment.md"
grep -q 'Bash is denied' "$comment" || fail "the stop was not published"
grep -q '^+half done' "$comment" || fail "the uncommitted diff is not in the stop comment"
grep -q '^+++ b/edit.txt' "$rd/uncommitted.patch" || fail "no patch file in the run record"
echo "  ok: published as a stop, with the diff in the comment and uncommitted.patch in the run record"
