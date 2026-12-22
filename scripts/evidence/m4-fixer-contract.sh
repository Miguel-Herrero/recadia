#!/usr/bin/env bash
# AC: agents/fixer/ has a contract: same repository permissions as the builder, may read observability but not personal data, cannot deploy or merge. make agents-check checks it.
set -euo pipefail
fail() { echo "  FAILED: $*"; exit 1; }
contract=agents/fixer/agent.yaml
builder=agents/builder/agent.yaml

echo "1) every contract in agents/ is valid, the fixer's included:"
make --no-print-directory agents-check | sed 's/^/  /'
[[ -f agents/fixer/instructions.md ]] || fail "no instructions"
bin/agentcontract env "$contract" | sed 's/^/  /'
eval "$(bin/agentcontract env "$contract")"
[[ "$AGENT_NAME" == fixer ]] || fail "name"
awk -v max="$AGENT_MAX_USD" -v min="$AGENT_MAX_MINUTES" 'BEGIN { exit !(max > 0 && min > 0) }' || fail "no budget"
echo "  budget: \$$AGENT_MAX_USD and $AGENT_MAX_MINUTES minutes"

echo
echo "2) the same repository permissions as the builder (files, shell allow and deny, no GitHub credential):"
shell_of() { awk '/^  shell:/{f=1} f' "$1" | sed '/^# /,$d'; }
[[ "$(shell_of "$contract")" == "$(shell_of "$builder")" ]] || fail "the shell permissions differ from the builder's"
grep -qx '  files: \[read, edit, write\]' "$contract" || fail "files differ from the builder's"
grep -qx 'github: none' "$contract" || fail "it may hold a GitHub credential"
echo "  ok: shell allow ($(shell_of "$contract" | grep -c '^      - ') entries) and deny identical to the builder's; files read, edit, write; github: none"

echo
echo "3) it can read observability and nothing that holds personal data; it cannot deploy or merge:"
cmcp="$(bin/agentcontract claude-mcp "$contract")"
servers="$(jq -r '.mcpServers | keys | join(",")' <<<"$cmcp")"
[[ "$servers" == "recadia-observability" ]] || fail "its servers are: $servers (only recadia-observability: not the ops gateway, which serves orders)"
settings="$(bin/agentcontract claude-settings "$contract")"
jq -e '.permissions.allow | index("mcp__recadia-observability")' <<<"$settings" >/dev/null || fail "observability is not allowed"
for denied in "Bash(git push *)" "Bash(gh *)" "Bash(sudo *)" "Bash(curl *)" "Read(~/.recadia/incident-truth/**)"; do
  jq -e --arg d "$denied" '.permissions.deny | index($d)' <<<"$settings" >/dev/null || fail "$denied is not denied"
done
jq -e '.permissions.defaultMode == "dontAsk" and .disableAllHooks == true' <<<"$settings" >/dev/null || fail "unlisted calls must be refused"
for cmd in kubectl argocd helm; do
  ! jq -e --arg c "Bash($cmd *)" '.permissions.allow | index($c)' <<<"$settings" >/dev/null || fail "it may run $cmd"
done
for c in 'merge a pull request' 'deploy' 'read personal data'; do grep -qx "  - $c" "$contract" || fail "the contract does not say it cannot: $c"; done
echo "  ok: servers: $servers; gh, git push, sudo, curl denied; no kubectl, argocd or helm; the seeded incidents' answer is denied;"
echo "      cannot: $(awk '/^cannot:/{f=1;next} f && /^  - /{sub(/^  - /,""); printf "%s; ", $0}' "$contract" | sed 's/; $//')"
for r in agents/runners/*.sh; do
  grep -q 'claude-settings "\$CONTRACT"' "$r" && grep -q 'claude-mcp "\$CONTRACT"' "$r" || fail "$r does not translate the whole contract"
done
echo "  ok: every runner translates permissions and servers"

echo
echo "4) the contract's rules are enforced: one without the push deny is rejected:"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
mkdir -p "$tmp/fixer"
grep -v '^      - git push$' "$contract" >"$tmp/fixer/agent.yaml"
cp agents/fixer/instructions.md "$tmp/fixer/"
out="$(bin/agentcontract check "$tmp/fixer/agent.yaml" 2>&1)" && fail "a fixer without the push deny was accepted"
grep -qF 'must include "git push"' <<<"$out" || fail "rejected for another reason: $out"
echo "  ok: ${out#*agent.yaml: }"
