#!/usr/bin/env bash
# Runs an agent on one issue: make agent ISSUE=<n> [AGENT=builder] [RUNNER=claude-code] [MODEL=<id>]
#
# The agent works in a fresh worktree, with no GitHub credential and no way to
# push. This script, not the agent, pushes the branch, opens the draft pull
# request (or comments on the issue when the agent stopped) and keeps a record
# of the run. See docs/playbook/agents.md.
#
# Overridable for the evidence: AGENT_GH (the gh command), AGENT_REMOTE,
# AGENT_RUNNERS (directory of runner adapters), AGENTCONTRACT (the tool).
set -euo pipefail

issue="${1:?usage: run.sh <issue number>}"
[[ "$issue" =~ ^[0-9]+$ ]] || { echo "issue must be a number, not $issue" >&2; exit 2; }
root="$(git rev-parse --show-toplevel)"
agent="${AGENT:-builder}"
runner="${RUNNER:-claude-code}"
gh_cmd="${AGENT_GH:-gh}"
remote="${AGENT_REMOTE:-origin}"
runners="${AGENT_RUNNERS:-$root/agents/runners}"
tool="${AGENTCONTRACT:-$root/bin/agentcontract}"
contract="$root/agents/$agent/agent.yaml"
upper="$(tr 'a-z-' 'A-Z_' <<<"$agent")"

log() { printf '%s %s\n' "$(date -u +%H:%M:%S)" "$*" >&2; }
die() { log "error: $*"; exit 1; }
gh() { command "$gh_cmd" "$@"; }

# 1. The kill switch comes before anything else: no worktree, no branch, no runner.
# Either place can pause agents; neither can override the other. An unset
# variable means on; one that cannot be read means off.
lower() { tr '[:upper:]' '[:lower:]'; }
for name in AGENTS_ENABLED "AGENT_${upper}_ENABLED"; do
  if [[ "$(lower <<<"${!name:-}")" == false ]]; then
    log "$name is false in the environment: agents are paused, nothing was done"; exit 3
  fi
  if out="$(gh variable get "$name" 2>&1)"; then
    if [[ "$(lower <<<"$out")" == false ]]; then
      log "$name is false in the repository: agents are paused, nothing was done"; exit 3
    fi
  elif ! grep -qi 'not found' <<<"$out"; then
    log "cannot read the repository variable $name ($out): not starting (fail closed)"; exit 3
  fi
done

[[ -f "$contract" ]] || die "no contract: agents/$agent/agent.yaml"
[[ -x "$runners/$runner.sh" ]] || die "no runner: $runners/$runner.sh"
"$tool" check "$contract" >&2 || die "the contract is not valid"
eval "$("$tool" env "$contract")"
model="${MODEL:-$AGENT_MODEL}"

# 2. The issue: open, and nobody already working on it.
issue_json="$(gh issue view "$issue" --json number,title,body,state,url)"
[[ "$(jq -r .state <<<"$issue_json")" == OPEN ]] || die "issue #$issue is not open"
title="$(jq -r .title <<<"$issue_json")"
issue_url="$(jq -r .url <<<"$issue_json")"
existing="$(gh pr list --state open --json url,body \
  --jq "map(select(.body | test(\"(?i)(closes|fixes|resolves) #$issue\\\\b\"))) | .[].url")"
[[ -z "$existing" ]] || die "an open pull request already addresses #$issue: $existing"

# 3. A fresh worktree from the latest main, never the caller's checkout.
run_id="$(date -u +%Y%m%dT%H%M%SZ)"
run_dir="$root/.agent-runs/$run_id-$agent-issue-$issue"
worktree="$root/.worktrees/$agent-issue-$issue-$run_id"
branch="agent/$agent/issue-$issue-$(tr 'A-Z' 'a-z' <<<"$run_id")"
mkdir -p "$run_dir" "$run_dir/no-gh-config"
git -C "$root" fetch --quiet "$remote" main
base="$(git -C "$root" rev-parse "$remote/main")"
git -C "$root" worktree add --quiet -b "$branch" "$worktree" "$base"
log "run $run_id: $agent on #$issue with $runner ($model), branch $branch"

{
  cat "$AGENT_INSTRUCTIONS"
  printf '\n---\n\n# Issue #%s: %s\n\n%s\n\n%s\n' "$issue" "$title" "$(jq -r .body <<<"$issue_json")" "$issue_url"
} >"$run_dir/prompt.md"

# 4. The agent runs with a scrubbed environment: no GitHub token or config, no
#    SSH agent, no git credential helper, and git refuses to push anywhere.
started="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
agent_env=(env -i
  HOME="$HOME" USER="${USER:-}" PATH="$PATH" LANG="${LANG:-en_US.UTF-8}" TERM=dumb
  TMPDIR="${TMPDIR:-/tmp}"
  GH_CONFIG_DIR="$run_dir/no-gh-config"
  GIT_TERMINAL_PROMPT=0
  GIT_CONFIG_COUNT=3
  GIT_CONFIG_KEY_0="remote.$remote.pushurl" GIT_CONFIG_VALUE_0="no-push://agents-cannot-push"
  GIT_CONFIG_KEY_1=credential.helper GIT_CONFIG_VALUE_1=
  GIT_CONFIG_KEY_2=core.sshCommand GIT_CONFIG_VALUE_2=false
  RUN_DIR="$run_dir" WORKTREE="$worktree" PROMPT_FILE="$run_dir/prompt.md"
  CONTRACT="$contract" AGENTCONTRACT="$tool" MODEL="$model" MAX_USD="$AGENT_MAX_USD"
)
[[ -z "${DOCKER_HOST:-}" ]] || agent_env+=(DOCKER_HOST="$DOCKER_HOST")

runner_status=0
"${agent_env[@]}" bash "$runners/$runner.sh" >"$run_dir/runner.log" 2>&1 &
pid=$!
# The watchdog must not hold this script's output open after the run ends.
( sleep $((AGENT_MAX_MINUTES * 60)) && kill -TERM "$pid" 2>/dev/null && touch "$run_dir/timed-out" ) >/dev/null 2>&1 &
watchdog=$!
wait "$pid" || runner_status=$?
pkill -P "$watchdog" 2>/dev/null || true
kill "$watchdog" 2>/dev/null || true
ended="$(date -u +%Y-%m-%dT%H:%M:%SZ)"

runner_json="$run_dir/runner.json"
[[ -s "$runner_json" ]] || echo '{}' >"$runner_json"
final="$(jq -r '.final_message // ""' "$runner_json")"
commits="$(git -C "$worktree" rev-list --count "$base..HEAD")"

# 5. Decide: a pull request, or a stop with its reason.
outcome=pr reason=""
if [[ -e "$run_dir/timed-out" ]]; then
  outcome=stopped reason="the run hit its time budget ($AGENT_MAX_MINUTES minutes)"
elif [[ "$runner_status" -ne 0 ]]; then
  outcome=stopped reason="the runner failed (exit $runner_status, $(jq -r '.subtype // "no result"' "$runner_json"); see runner.log)"
elif [[ "$final" == STOPPED:* ]]; then
  outcome=stopped reason="${final#STOPPED: }"
elif [[ "$commits" -eq 0 ]]; then
  outcome=stopped reason="the agent made no commit"
elif git -C "$worktree" log --format=%B "$base..HEAD" | grep -Eiq 'co-authored-by|generated with|claude\.ai/code'; then
  outcome=stopped reason="a commit message carries AI attribution, which the repository forbids"
fi

pr_url=""
if [[ "$outcome" == pr ]]; then
  body="$run_dir/pr-body.md"
  {
    printf '%s\n\nCloses #%s\n' "$final" "$issue"
    missing="$(jq -r .body <<<"$issue_json" | grep -oE 'make evidence AC=[a-z0-9-]+' | sort -u |
      while read -r line; do grep -qF "$line" <<<"$final" || echo "$line"; done)"
    if [[ -n "$missing" ]]; then
      printf '\n## Evidence named by the issue\n\nThe evidence workflow runs each of these.\n\n'
      sed 's/^/- `/; s/$/`/' <<<"$missing"
    fi
  } >"$body"
  git -C "$worktree" push --quiet -u "$remote" "$branch"
  pr_url="$(gh pr create --draft --base main --head "$branch" --title "$title" --body-file "$body")"
  log "opened $pr_url"
fi

# 6. The record: who ran, on what, with which model and harness, at what cost.
record="$run_dir/record.json"
jq -n --arg run_id "$run_id" --arg agent "$agent" --argjson issue "$issue" --arg issue_url "$issue_url" \
  --arg runner "$runner" --arg model "$model" --arg base "$base" --arg branch "$branch" \
  --arg started "$started" --arg ended "$ended" --argjson runner_status "$runner_status" \
  --arg outcome "$outcome" --arg reason "$reason" --arg pr_url "$pr_url" --argjson commits "$commits" \
  --slurpfile r "$runner_json" '{
    run_id: $run_id, agent: $agent, issue: $issue, issue_url: $issue_url,
    harness: ($r[0].harness // $runner), harness_version: ($r[0].harness_version // null),
    model_requested: $model, models_used: ($r[0].models_used // null),
    base_sha: $base, branch: $branch, started_at: $started, ended_at: $ended,
    runner_exit_status: $runner_status, outcome: $outcome, reason: (if $reason == "" then null else $reason end),
    pull_request: (if $pr_url == "" then null else $pr_url end), commits: $commits,
    cost_usd: ($r[0].cost_usd // null), input_tokens: ($r[0].input_tokens // null),
    output_tokens: ($r[0].output_tokens // null), turns: ($r[0].turns // null)
  }' >"$record"

summary="$run_dir/record.md"
jq -r '"**Agent run** `\(.run_id)`\n\n| | |\n|---|---|\n" +
  ([["Agent", .agent], ["Harness", "\(.harness) \(.harness_version // "")"], ["Model requested", .model_requested],
    ["Models used", ((.models_used // []) | join(", "))], ["Base", .base_sha[0:7]], ["Started", .started_at], ["Ended", .ended_at],
    ["Outcome", .outcome], ["Commits", (.commits | tostring)], ["Cost (USD)", ((.cost_usd // "not reported") | tostring)],
    ["Tokens in / out", "\(.input_tokens // "?") / \(.output_tokens // "?")"], ["Turns", ((.turns // "?") | tostring)]]
   | map("| \(.[0]) | \(.[1]) |") | join("\n"))' "$record" >"$summary"

if [[ "$outcome" == pr ]]; then
  gh pr comment "$pr_url" --body-file "$summary" >/dev/null
  git -C "$root" worktree remove --force "$worktree"
  log "done: $pr_url (record: ${run_dir#"$root"/}/record.json)"
  exit 0
fi

{
  printf 'The builder agent stopped without opening a pull request: %s\n\n' "$reason"
  [[ -z "$final" ]] || printf '<details>\n<summary>Its last message</summary>\n\n%s\n\n</details>\n\n' "$final"
  cat "$summary"
} >"$run_dir/stop-comment.md"
gh issue comment "$issue" --body-file "$run_dir/stop-comment.md" >/dev/null
log "stopped: $reason (worktree kept at ${worktree#"$root"/})"
exit 4
