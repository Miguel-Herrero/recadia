#!/usr/bin/env bash
# AC: a final message that is not STOPPED: and lacks a section of the description is never published:
# on a new run no pull request is opened and the run stops; on a continued run the commits are pushed,
# the description is left as it was and the message is posted as a comment. On a continued run, an
# evidence named in the current description must still be named in the new one.
# Uses a throwaway repository, a gh stub and a runner with no model.
source scripts/agent/testdata/sandbox.sh
fail() { echo "  FAILED: $*"; exit 1; }
branch_of() { git -C "$sandbox/origin.git" for-each-ref --format='%(refname:short)' "refs/heads/agent/builder/issue-$1-*"; }

echo "1) a new run whose message lacks sections (fixture issue 111):"
run_agent 111
[[ "$status" -eq 4 ]] || { echo "$out"; fail "exit $status, want 4"; }
[[ ! -e "$GH_STUB_DIR/calls" ]] || ! grep -q 'pr create' "$GH_STUB_DIR/calls" || fail "a pull request was opened"
grep -q 'not a complete description (missing: ## How it was verified, ## Post-deploy prediction, ## Risk)' "$GH_STUB_DIR/issue-comment.md" || fail "the stop comment does not say why"
[[ -z "$(branch_of 111)" ]] || fail "the branch was pushed"
echo "  ok: exit 4, no PR, nothing pushed: $(head -1 "$GH_STUB_DIR/issue-comment.md")"

continued() { # continued <issue> <description>: a first run, then a continued one
  run_agent "$1"
  [[ "$status" -eq 0 ]] || { echo "$out"; fail "first run of #$1: exit $status"; }
  head="$(branch_of "$1")"
  first="$(git -C "$sandbox/origin.git" rev-parse "$head")"
  sleep 1 # run ids have one-second resolution
  rm -f "$GH_STUB_DIR/pr-edit-body.md" "$GH_STUB_DIR/pr-comments-all.md"
  export GH_STUB_PR_HEAD="$head" GH_STUB_PR_ISSUE="$1" GH_STUB_PR_BODY="$2"
  status=0; out="$(cd "$work" && PR=900 scripts/agent/run.sh "$1" 2>&1)" || status=$?
  [[ "$status" -eq 0 ]] || { echo "$out"; fail "continued run of #$1: exit $status"; }
  [[ "$(git -C "$sandbox/origin.git" rev-parse "$head~1")" == "$first" ]] || fail "the commits were not pushed on top"
  [[ ! -e "$GH_STUB_DIR/pr-edit-body.md" ]] || fail "the description was replaced"
}
current=$'## What and why\nFirst version.\n\n## How it was verified\n- `make evidence AC=fixture-one`: PASS\n\n## Post-deploy prediction\nNo runtime change.\n\n## Risk\nLow.'

echo
echo "2) a continued run that ends with a chat reply (fixture issue 109):"
continued 109 "$current"
grep -q 'the description was not updated: the final message is not a complete description' "$GH_STUB_DIR/pr-comments-all.md" || fail "the comment does not say why"
grep -q 'Thanks, I fixed the empty case' "$GH_STUB_DIR/pr-comments-all.md" || fail "the message was not posted"
echo "  ok: commits pushed, description untouched, the message is a comment: $(head -1 "$GH_STUB_DIR/pr-comments-all.md")"

echo
echo "3) a continued run whose description no longer names an evidence (fixture issue 110):"
sleep 1
continued 110 "$current"$'\n- `make evidence AC=fixture-two`: PASS'
grep -q 'drops evidence the current description names: `make evidence AC=fixture-one`' "$GH_STUB_DIR/pr-comments-all.md" || fail "the comment does not name the missing evidence"
echo "  ok: commits pushed, description untouched: $(head -1 "$GH_STUB_DIR/pr-comments-all.md")"

echo
echo "4) a continued run that names only a longer id, AC=fixture-one-extra, for AC=fixture-one (fixture issue 113):"
sleep 1
continued 113 "$current"
grep -q 'drops evidence the current description names: `make evidence AC=fixture-one`' "$GH_STUB_DIR/pr-comments-all.md" || fail "a longer id counted as naming the shorter one"
echo "  ok: the match is exact, description untouched: $(head -1 "$GH_STUB_DIR/pr-comments-all.md")"
