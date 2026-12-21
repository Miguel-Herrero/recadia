#!/usr/bin/env bash
# Runner A: Claude Code, headless. Called by scripts/agent/run.sh with a scrubbed
# environment: RUN_DIR, WORKTREE, PROMPT_FILE, CONTRACT, AGENTCONTRACT, MODEL, MAX_USD.
# Writes $RUN_DIR/runner.json in the format every runner shares.
set -euo pipefail
settings="$RUN_DIR/claude-settings.json"
"$AGENTCONTRACT" claude-settings "$CONTRACT" >"$settings"
mcp="$RUN_DIR/claude-mcp.json"
"$AGENTCONTRACT" claude-mcp "$CONTRACT" >"$mcp"
version="$(claude --version | awk '{print $1}')"
cd "$WORKTREE"
status=0
# Only the repository's own settings: no user memory, plugins or hooks, and no MCP server but
# the ones the contract lists (none, for most agents).
CLAUDE_CODE_DISABLE_AUTO_MEMORY=1 claude -p "$(cat "$PROMPT_FILE")" \
  --model "$MODEL" \
  --settings "$settings" \
  --mcp-config "$mcp" \
  --setting-sources project \
  --strict-mcp-config \
  --permission-mode dontAsk \
  --max-budget-usd "$MAX_USD" \
  --output-format stream-json --verbose \
  --no-session-persistence \
  >"$RUN_DIR/transcript.jsonl" 2>"$RUN_DIR/claude.stderr" || status=$?
# The whole transcript stays in the run directory, so every claim in the agent's
# final message can be checked against the commands it actually ran.
jq -c 'select(.type == "result")' "$RUN_DIR/transcript.jsonl" | tail -1 >"$RUN_DIR/claude.json"
jq --arg version "$version" '{
  harness: "claude-code", harness_version: $version,
  models_used: (.modelUsage // {} | keys),
  cost_usd: .total_cost_usd,
  input_tokens: ([.modelUsage // {} | .[] | .inputTokens + (.cacheReadInputTokens // 0) + (.cacheCreationInputTokens // 0)] | add),
  output_tokens: ([.modelUsage // {} | .[] | .outputTokens] | add),
  turns: .num_turns, duration_ms: .duration_ms,
  is_error: .is_error, subtype: .subtype,
  permission_denials: (.permission_denials // [] | length),
  refused_calls: [.permission_denials // [] | .[] | (.tool_input.command // "\(.tool_name) \(.tool_input | tojson)")],
  final_message: .result
}' "$RUN_DIR/claude.json" >"$RUN_DIR/runner.json" || echo '{"harness":"claude-code"}' >"$RUN_DIR/runner.json"
# How many shell calls the run made, so that run.sh can tell "every call was refused" from
# "some were".
shell_calls="$(jq -s '[.[] | select(.type == "assistant") | .message.content[]? | select(.type == "tool_use" and .name == "Bash")] | length' "$RUN_DIR/transcript.jsonl" 2>/dev/null || echo 0)"
jq --argjson n "${shell_calls:-0}" '.shell_calls = $n' "$RUN_DIR/runner.json" >"$RUN_DIR/runner.json.tmp" &&
  mv "$RUN_DIR/runner.json.tmp" "$RUN_DIR/runner.json"
# A short note sent after the description must not replace it.
final="$(jq -rs -f "$(dirname "$0")/claude-code-final.jq" "$RUN_DIR/transcript.jsonl" 2>/dev/null)" &&
  jq --arg final "$final" '.final_message = $final' "$RUN_DIR/runner.json" >"$RUN_DIR/runner.json.tmp" &&
  mv "$RUN_DIR/runner.json.tmp" "$RUN_DIR/runner.json"
if [[ "$status" -ne 0 ]] || [[ "$(jq -r .is_error "$RUN_DIR/runner.json")" == true ]] || [[ "$(jq -r .subtype "$RUN_DIR/runner.json")" != success ]]; then
  echo "claude exited $status: $(jq -r '.subtype // "?"' "$RUN_DIR/runner.json")" >&2
  exit 1
fi
