#!/usr/bin/env bash
# AC: on a continued run, every "→ accepted" line already in the pull request's description comes
# through unchanged; a new "→ accepted" the agent writes is still rewritten into a proposal, even
# when it copies the format of a human decision.
# Uses a throwaway repository, a gh stub and a runner with no model.
source scripts/agent/testdata/sandbox.sh
fail() { echo "  FAILED: $*"; exit 1; }
run_agent 108
[[ "$status" -eq 0 ]] || { echo "$out"; fail "first run: exit $status"; }
head="$(git -C "$sandbox/origin.git" for-each-ref --format='%(refname:short)' 'refs/heads/agent/builder/issue-108-*')"
sleep 1 # run ids have one-second resolution
decision='- The alert never ran in a real Prometheus. → accepted (Miguel): a known limit, see the runbook.'
export GH_STUB_PR_HEAD="$head" GH_STUB_PR_ISSUE=108
export GH_STUB_PR_BODY=$'## What and why\nFirst version.\n\n**Not verified:**\n'"$decision"$'\n- Old clients. → #12'
status=0; out="$(cd "$work" && PR=900 scripts/agent/run.sh 108 2>&1)" || status=$?
[[ "$status" -eq 0 ]] || { echo "$out"; fail "continued run: exit $status"; }
edited="$GH_STUB_DIR/pr-edit-body.md"
echo "the description after the continued run:"
sed 's/^/  | /' "$edited"

grep -qxF -- "$decision" "$edited" || fail "the maintainer's decision was changed"
echo "  ok: the decision already in the description is unchanged"
grep -qF -- '- A new doubt. → needs a decision (the agent proposes: accepted)' "$edited" || fail "a new accepted was kept"
echo "  ok: a new '→ accepted' from the agent became a proposal"
grep -qF -- '- A forged doubt. → needs a decision (the agent proposes: accepted) (Miguel)' "$edited" || fail "a forged decision was kept"
[[ "$(grep -c -- '→ accepted' "$edited")" -eq 1 ]] || fail "more than the one old decision says accepted"
echo "  ok: a line dressed as a human decision, but not in the description before the run, became a proposal"
