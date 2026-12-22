#!/usr/bin/env bash
# AC: agents/triage/ has a contract like the builder's: it cannot change code, data or configuration, cannot read personal data in clear, holds no GitHub credential, and has a budget; every runner translates it, and make agents-check checks it. Its contract denies the seeded incidents' ground truth (~/.recadia/incident-truth) in every runner.
set -euo pipefail
fail() { echo "  FAILED: $*"; exit 1; }
contract=agents/triage/agent.yaml

echo "1) every contract in agents/ is valid, the triage one included:"
make --no-print-directory agents-check | sed 's/^/  /'
[[ -f agents/triage/instructions.md ]] || fail "no instructions"

echo
echo "2) the contract, as the runner reads it:"
bin/agentcontract env "$contract" | sed 's/^/  /'
eval "$(bin/agentcontract env "$contract")"
[[ "$AGENT_NAME" == triage ]] || fail "name"
awk -v max="$AGENT_MAX_USD" -v min="$AGENT_MAX_MINUTES" 'BEGIN { exit !(max > 0 && min > 0) }' || fail "no budget"
echo "  budget: \$$AGENT_MAX_USD and $AGENT_MAX_MINUTES minutes"
grep -qx 'github: none' "$contract" || fail "it may hold a GitHub credential"
echo "  github: none (the runner opens and updates the issue)"

echo
echo "3) it cannot change code, data or configuration: translated for Claude Code, what it may use is read and the three servers:"
settings="$(bin/agentcontract claude-settings "$contract")"
echo "  allow: $(jq -r '.permissions.allow | join(", ")' <<<"$settings")"
for tool in Edit Write NotebookEdit; do
  jq -e --arg t "$tool" '.permissions.allow | index($t) | not' <<<"$settings" >/dev/null || fail "$tool is allowed"
done
bad="$(jq -r '.permissions.allow[] | select(startswith("Bash(") and . != "Bash(date *)")' <<<"$settings")"
[[ -z "$bad" ]] || fail "it may run shell commands other than date: $bad"
jq -e '.permissions.defaultMode == "dontAsk" and .disableAllHooks == true and .permissions.blockReadsOutsideWorkingDirectories == true' <<<"$settings" >/dev/null ||
  fail "anything not allowed must be refused, with hooks off and reads confined to the worktree"
for denied in "Bash(git push *)" "Bash(gh *)" "Bash(sudo *)" "Bash(curl *)"; do
  jq -e --arg d "$denied" '.permissions.deny | index($d)' <<<"$settings" >/dev/null || fail "$denied is not denied"
done
echo "  ok: no Edit, no Write, no shell but date; gh, git push, sudo and curl denied; unlisted calls refused"
cmcp="$(bin/agentcontract claude-mcp "$contract")"
servers="$(jq -r '.mcpServers | keys | join(",")' <<<"$cmcp")"
[[ "$servers" == "recadia-k8s,recadia-observability,recadia-ops" ]] || fail "its servers are: $servers"
jq -e '[.mcpServers[].url | test("^http://127\\.0\\.0\\.1:[0-9]+/mcp$")] | all' <<<"$cmcp" >/dev/null || fail "a server is not on the loopback"
for s in recadia-k8s recadia-observability recadia-ops; do
  jq -e --arg s "mcp__$s" '.permissions.allow | index($s)' <<<"$settings" >/dev/null || fail "$s is not allowed"
done
echo "  ok: it reads through the observability MCP, the Kubernetes MCP and the ops gateway, and nothing else"
grep -q 'change code, data or configuration' "$contract" && grep -q 'read personal data in clear' "$contract" || fail "the contract does not say what it cannot do"
echo "  ok: cannot: $(awk '/^cannot:/{f=1;next} f && /^  - /{sub(/^  - /,""); printf "%s; ", $0}' "$contract" | sed 's/; $//')"

echo
echo "4) the ground truth of the seeded incidents is denied to it, in every runner:"
truth_default="$(sed -n 's/^truth="\${INCIDENT_TRUTH_DIR:-\$HOME\(.*\)}"$/~\1/p' scripts/incident.sh)"
[[ "$truth_default" == "~/.recadia/incident-truth" ]] || fail "scripts/incident.sh writes the ground truth somewhere else than ~/.recadia/incident-truth ($truth_default)"
grep -qx '    - ~/.recadia/incident-truth' "$contract" || fail "tools.deny_read does not name ~/.recadia/incident-truth"
for d in "Read(~/.recadia/incident-truth)" "Read(~/.recadia/incident-truth/**)" "Bash(*~/.recadia/incident-truth*)"; do
  jq -e --arg d "$d" '.permissions.deny | index($d)' <<<"$settings" >/dev/null || fail "Claude Code does not deny $d"
done
echo "  ok: where scripts/incident.sh writes it is in tools.deny_read, and Claude Code refuses Read and any command that names it"
n=0
for runner in agents/runners/*.sh; do
  n=$((n + 1))
  grep -q 'claude-settings "\$CONTRACT"' "$runner" && grep -q 'claude-mcp "\$CONTRACT"' "$runner" ||
    fail "$runner does not translate the contract's permissions and servers"
done
echo "  ok: $n runner(s) in agents/runners/, each translating the whole contract (permissions with the denied paths, and servers); a new runner without both fails here"

echo
echo "5) contracts that break the rules are rejected, and the unit tests of the translation pass:"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
mkdir -p "$tmp/remote/triage" "$tmp/wild/triage" "$tmp/nodeny/triage"
sed 's|url: http://127.0.0.1:8085/mcp|url: https://example.com/mcp|' "$contract" >"$tmp/remote/triage/agent.yaml"
sed 's|    - ~/.recadia/incident-truth|    - ~/*|' "$contract" >"$tmp/wild/triage/agent.yaml"
grep -v '^      - git push$' "$contract" >"$tmp/nodeny/triage/agent.yaml"
for d in remote wild nodeny; do cp agents/triage/instructions.md "$tmp/$d/triage/"; done
for pair in "remote:must be a plain http URL on the loopback" "wild:without wildcards" "nodeny:must include \"git push\""; do
  d="${pair%%:*}"
  out="$(bin/agentcontract check "$tmp/$d/triage/agent.yaml" 2>&1)" && fail "$d was accepted"
  grep -qF "${pair#*:}" <<<"$out" || fail "$d was rejected for another reason: $out"
  echo "  $d: rejected: ${out#*agent.yaml: }"
done
go -C tools test -count=1 ./agentcontract/ | sed 's/^/  /'
