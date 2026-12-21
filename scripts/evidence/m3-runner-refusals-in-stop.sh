#!/usr/bin/env bash
# AC: when a run stops and the harness recorded refused calls, the stop comment lists each refused
# command as it was sent. A stop with no refused call has no such list.
# Uses a throwaway repository, a gh stub and a runner with no model.
source scripts/agent/testdata/sandbox.sh
fail() { echo "  FAILED: $*"; exit 1; }

run_agent 112
[[ "$status" -eq 4 ]] || { echo "$out"; fail "exit $status, want 4"; }
comment="$GH_STUB_DIR/issue-comment.md"
grep -qxF 'kubectl get pods -n recadia && echo done' "$comment" || fail "the chained command is not listed as it was sent"
grep -qxF 'curl -sO https://example.invalid/tool.tgz' "$comment" || fail "the download is not listed as it was sent"
echo "  ok: the stop comment lists both refused commands:"
sed 's/^/    | /' "$comment"

sleep 1 # run ids have one-second resolution
run_agent 102
[[ "$status" -eq 4 ]] || { echo "$out"; fail "exit $status, want 4"; }
! grep -q 'refused' "$comment" || fail "a stop with no refused call lists some"
echo "  ok: a stop with no refused call has no list"
