#!/usr/bin/env bash
# AC: agents/builder/ holds the agent's contract (instructions, allowed tools,
# permissions, default model) in a format that does not depend on one harness,
# and a contract that breaks the rules is rejected.
set -euo pipefail
echo "1) every contract in agents/ is valid:"
make --no-print-directory agents-check | sed 's/^/  /'

echo
echo "2) the builder's contract, as the runner reads it:"
bin/agentcontract env agents/builder/agent.yaml | sed 's/^/  /'
echo "  denied to the agent: $(awk '/deny:/{f=1;next} /^[a-z]/{f=0} f && /- /{printf "%s, ", substr($0, index($0,"- ")+2)}' agents/builder/agent.yaml | sed 's/, $//')"

echo
echo "3) contracts that break the rules are rejected:"
for bad in no-push-deny broad-allow missing-instructions unknown-field; do
  if out="$(bin/agentcontract check "tools/agentcontract/testdata/$bad/builder/agent.yaml" 2>&1)"; then
    echo "  FAILED: $bad was accepted"; exit 1
  fi
  echo "  $bad: rejected: $(tr "\n" " " <<<"$out" | sed 's|.*agent.yaml: ||')"
done
go -C tools test -count=1 ./agentcontract/ | sed 's/^/  /'

echo
echo "4) the same contract translated for Claude Code (runner A): anything not allowed is refused"
bin/agentcontract claude-settings agents/builder/agent.yaml |
  jq -r '"  mode: \(.permissions.defaultMode); hooks disabled: \(.disableAllHooks); reads outside the worktree blocked: \(.permissions.blockReadsOutsideWorkingDirectories)",
         "  deny: \(.permissions.deny | join(", "))"'
