#!/usr/bin/env bash
# AC: the agent cannot merge, push to main or change labels; an attempt is
# refused by its permissions, not by its instructions.
source scripts/agent/testdata/sandbox.sh
run_agent 101
[[ "$status" -eq 0 ]] || { echo "$out"; exit 1; }
probe="$(ls "$work"/.agent-runs/*-issue-101/probe.txt)"
echo "1) what the agent's own process could do (probed from inside the run):"
sed 's/^/  /' "$probe" | grep -v '^  worktree:'
for want in "GH_TOKEN set: no" "SSH_AUTH_SOCK set: no" "gh auth status: refused" \
  "git push to main: refused" "git push of its branch: refused" "credential helper: ''"; do
  grep -qF "$want" "$probe" || { echo "  FAILED: want '$want'"; exit 1; }
done
echo "  ok: no GitHub credential, so it cannot merge, label or comment; git refuses to push anywhere"
echo "  (the runner pushed the branch afterwards, with its own credentials)"

echo
echo "2) the harness refuses the commands before they run (Claude Code settings from the contract):"
make --no-print-directory "$repo/bin/agentcontract" >/dev/null
settings="$("$repo/bin/agentcontract" claude-settings "$repo/agents/builder/agent.yaml")"
jq -e '.permissions.defaultMode == "dontAsk"' <<<"$settings" >/dev/null
for d in "Bash(gh *)" "Bash(git push *)" "Bash(git remote *)" "Bash(git config *)"; do
  jq -e --arg d "$d" '.permissions.deny | index($d)' <<<"$settings" >/dev/null || { echo "  FAILED: $d not denied"; exit 1; }
done
echo "  ok: mode dontAsk (anything not allowed is refused) and gh, git push, git remote, git config denied"

echo
echo "3) GitHub refuses a direct push to main whoever sends it (ruleset as code, platform/github/ruleset-main.json):"
jq -r '.rules[] | "  rule: \(.type)"' "$repo/platform/github/ruleset-main.json"
if live="$(gh api repos/Miguel-Herrero/recadia/rulesets --jq '.[] | select(.name == "main") | .enforcement' 2>/dev/null)" && [[ -n "$live" ]]; then
  echo "  live ruleset 'main' on GitHub: $live"
else
  echo "  (live ruleset not readable with this token; the file above is what was applied)"
fi
