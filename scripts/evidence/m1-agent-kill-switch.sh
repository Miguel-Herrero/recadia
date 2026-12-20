#!/usr/bin/env bash
# AC: with AGENTS_ENABLED=false (repository variable or environment) the run
# stops before doing anything. Also the per-agent switch, and a variable that
# cannot be read (fail closed). Neither place can override the other.
source scripts/agent/testdata/sandbox.sh
check() { # check <case> then assert nothing happened
  local what="$1"
  : >"$GH_STUB_DIR/calls"
  run_agent 101
  [[ "$status" -eq 3 ]] || { echo "$out"; echo "  FAILED: $what: exit $status, want 3"; exit 1; }
  if grep -qvE '^gh variable get ' "$GH_STUB_DIR/calls"; then echo "  FAILED: $what: it called $(grep -vE '^gh variable get ' "$GH_STUB_DIR/calls" | head -1)"; exit 1; fi
  if [[ -d "$work/.agent-runs" || -d "$work/.worktrees" ]] || git -C "$work" for-each-ref refs/heads/agent | grep -q .; then
    echo "  FAILED: $what: something was created"; exit 1
  fi
  echo "  ok: $what: exit 3, no issue read, no worktree, branch or record ($(tail -1 <<<"$out" | cut -d' ' -f2-))"
}
AGENTS_ENABLED=false check "environment AGENTS_ENABLED=false"
GH_STUB_VAR_AGENTS_ENABLED=false check "repository variable AGENTS_ENABLED=false"
GH_STUB_VAR_AGENT_BUILDER_ENABLED=FALSE check "repository variable AGENT_BUILDER_ENABLED=FALSE"
AGENTS_ENABLED=true GH_STUB_VAR_AGENTS_ENABLED=false check "environment true does not override repository false"
AGENTS_ENABLED=true GH_STUB_UNREADABLE=1 check "variables unreadable, even with the environment set to true"
echo
echo "control: with the switches unset the same run goes ahead"
run_agent 101
[[ "$status" -eq 0 ]] || { echo "$out"; exit 1; }
echo "  ok: exit 0"
