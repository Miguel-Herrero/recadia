#!/usr/bin/env bash
# AC: make agent AGENT=auditor PR=<n> runs the auditor with the issue and the diff only (never the PR's description, comments or the builder's run record), and the runner posts one comment with a verdict per criterion; the contract lets it read and run, never edit, commit, push or label; the docs say how to run it and read a verdict.
# Uses a throwaway repository, a gh stub and a runner with no model.
source scripts/agent/testdata/sandbox.sh
fail() { echo "  FAILED: $*"; exit 1; }
export GH_STUB_PR_HEAD=feature/audited

echo "0) a pull request branch on origin, and a builder run record the auditor must not see:"
git -C "$work" switch --quiet -c feature/audited
echo "the change" >"$work/change.txt"
git -C "$work" add change.txt
git -C "$work" commit --quiet -m "feat: the change"
git -C "$work" push --quiet origin feature/audited
git -C "$work" switch --quiet main
mkdir -p "$work/.agent-runs/20260101T000000Z-builder-issue-105"
echo '{"note": "BUILDER-RUN-RECORD-MARKER"}' >"$work/.agent-runs/20260101T000000Z-builder-issue-105/record.json"
echo "  ok: feature/audited has one commit on top of main"

last_run() { ls -d "$work"/.agent-runs/*-auditor-pr-900 | sort | tail -1; }

echo
echo "1) the contract: it can read and run, and cannot edit, commit, push, label or comment:"
settings="$("$repo/bin/agentcontract" claude-settings "$repo/agents/auditor/agent.yaml")"
jq -e '.permissions.allow | index("Read")' <<<"$settings" >/dev/null || fail "it cannot read"
jq -e '.permissions.allow | index("Bash(make *)")' <<<"$settings" >/dev/null || fail "it cannot run make"
for tool in Edit Write; do
  jq -e --arg t "$tool" '.permissions.allow | index($t) | not' <<<"$settings" >/dev/null || fail "$tool is allowed"
done
for denied in "Bash(git commit *)" "Bash(git add *)" "Bash(git push *)" "Bash(gh *)" "Bash(sed *)"; do
  jq -e --arg d "$denied" '.permissions.deny | index($d)' <<<"$settings" >/dev/null || fail "$denied is not denied"
  jq -e --arg d "$denied" '.permissions.allow | index($d) | not' <<<"$settings" >/dev/null || fail "$denied is allowed"
done
[[ "$(jq -r .permissions.defaultMode <<<"$settings")" == dontAsk ]] || fail "not in dontAsk mode"
grep -qx 'github: none' "$repo/agents/auditor/agent.yaml" || fail "the contract gives it GitHub access"
echo "  ok: Read and make allowed; Edit and Write absent; git commit, git add, git push, gh and sed denied; github: none"
"$repo/bin/agentcontract" check "$repo/agents/auditor/agent.yaml" | sed 's/^/  /'

dry="$(cd "$repo" && make --no-print-directory -n agent AGENT=auditor PR=7)"
grep -qF 'scripts/agent/audit.sh "7"' <<<"$dry" || fail "make agent AGENT=auditor PR=7 does not reach audit.sh"
(cd "$repo" && make --no-print-directory -n agent AGENT=auditor 2>&1 | grep -q 'usage: make agent AGENT=auditor PR=<n>') || fail "no usage message without PR"
echo "  ok: make agent AGENT=auditor PR=7 runs scripts/agent/audit.sh 7; without PR it prints its usage"

echo
echo "2) a pull request whose issue has three criteria (fixture issue 105, pull request 900):"
: >"$GH_STUB_DIR/calls"
GH_STUB_PR_ISSUE=105 run_audit 900
[[ "$status" -eq 0 ]] || { echo "$out"; fail "exit $status"; }
[[ "$(grep -c '^gh pr comment' "$GH_STUB_DIR/calls")" -eq 1 ]] || fail "not exactly one comment"
comment="$GH_STUB_DIR/pr-comment.md"
grep -qE '^\| 1 \| One holds\. \| \*\*PASS\*\* \| fixture-one \|' "$comment" || fail "no PASS row for criterion 1"
grep -qE '^\| 2 \| Two does not hold\. \| \*\*FAIL\*\* \|' "$comment" || fail "no FAIL row for criterion 2"
grep -qE '^\| 3 \| Three is not proven\. \| \*\*NOT-EVIDENCE\*\* \|' "$comment" || fail "no NOT-EVIDENCE row for criterion 3"
echo "  ok: one comment, one row per criterion:"
grep -E '^\| [0-9] ' "$comment" | sed 's/^/    /'
grep -q '^PASS 1, FAIL 1, NOT-EVIDENCE 1\.$' "$comment" || fail "no tally"
! grep -Eiq 'co-authored-by|generated with' "$comment" || fail "attribution in the comment"
run="$(last_run)"
[[ "$(git -C "$work" rev-parse origin/feature/audited)" == "$(jq -r .audited_sha "$run/record.json")" ]] || fail "it did not audit the head commit"
echo "  ok: it audited the head commit of the branch ($(jq -r '.audited_sha[0:7]' "$run/record.json"))"
[[ "$(git -C "$work" rev-parse origin/main)" == "$(jq -r .base_sha "$run/record.json")" ]] || fail "wrong base"
[[ ! -d "$(sed -n 's/^worktree: //p' "$run/probe.txt")" ]] || fail "the worktree was left behind"

echo
echo "3) what the auditor was given:"
prompt="$run/seen-prompt.md"
grep -q 'Two does not hold' "$prompt" && grep -q 'Evidence ids: fixture-one,fixture-two' "$prompt" || fail "the prompt lacks the issue's criteria or evidence ids"
grep -q '^+the change$' "$prompt" || fail "the prompt lacks the diff"
echo "  ok: the issue (criteria and evidence ids) and the diff, which adds: $(grep '^+the change$' "$prompt")"
for secret in "First version." "Please also cover the empty case" "Agent run" "BUILDER-RUN-RECORD-MARKER" "reviewer"; do
  ! grep -qF "$secret" "$prompt" || fail "the prompt contains '$secret'"
done
echo "  ok: nothing of the pull request's description, its comments or the builder's run record is in the prompt"
requested="$(grep '^gh pr view' "$GH_STUB_DIR/calls")"
! grep -Eq -e '--json[^-]*(body|comments)' <<<"$requested" || fail "it asked GitHub for the description or the comments: $requested"
echo "  ok: it never asked GitHub for them either: $requested"
grep -q 'run records inside the checkout: no' "$run/probe.txt" || fail "run records are inside the checkout"
echo "  ok: the checkout holds no run records"

echo
echo "4) a verdict that skips a criterion is not posted (fixture issue 106):"
sleep 1
: >"$GH_STUB_DIR/calls"
GH_STUB_PR_ISSUE=106 run_audit 900
[[ "$status" -eq 4 ]] || { echo "$out"; fail "exit $status, want 4"; }
grep -q 'stopped without a verdict: its message does not give exactly one verdict for each of the 2 criteria' "$GH_STUB_DIR/pr-comment.md" || fail "no explanation"
! grep -q '^| 1 ' "$GH_STUB_DIR/pr-comment.md" || fail "a partial verdict was posted"
echo "  ok: exit 4, and the comment says why instead of a table"

echo
echo "5) an auditor that touches the checkout loses its verdict (fixture issue 107):"
sleep 1
GH_STUB_PR_ISSUE=107 run_audit 900
[[ "$status" -eq 4 ]] || { echo "$out"; fail "exit $status, want 4"; }
grep -q 'changed the checkout' "$GH_STUB_DIR/pr-comment.md" || fail "the edit was not caught"
echo "  ok: exit 4: $(head -1 "$GH_STUB_DIR/pr-comment.md")"

echo
echo "6) the kill switch stops it before anything else:"
sleep 1
: >"$GH_STUB_DIR/calls"
AGENT_AUDITOR_ENABLED=false GH_STUB_PR_ISSUE=105 run_audit 900
[[ "$status" -eq 3 ]] || { echo "$out"; fail "exit $status, want 3"; }
! grep -q '^gh pr view' "$GH_STUB_DIR/calls" || fail "it read the pull request first"
echo "  ok: exit 3, no pull request read"

echo
echo "7) the playbook says how to run it and how to read a verdict:"
agents_doc="$repo/docs/playbook/agents.md" evidence_doc="$repo/docs/playbook/evidence.md"
grep -qF 'make agent AGENT=auditor PR=<n>' "$agents_doc" || fail "agents.md does not say how to run it"
grep -qF 'make agent-evals' "$agents_doc" || fail "agents.md does not say how to run the evals"
for v in PASS FAIL NOT-EVIDENCE; do
  grep -qF "**$v**" "$evidence_doc" || fail "evidence.md does not explain $v"
done
echo "  ok: agents.md has the commands; evidence.md explains PASS, FAIL and NOT-EVIDENCE"
