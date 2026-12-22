# shellcheck shell=bash disable=SC2154
# Sourced by run.sh and audit.sh: what every agent run does the same way.
# The caller defines log, gh, $upper (the agent name in capitals), $remote,
# $run_dir, $worktree, $contract, $tool, $model and $AGENT_MAX_USD.

# The marker the triage agent puts on an incident, one line: the alert, and the target when the alert
# has one. triage.sh writes it, run.sh (the fixer) reads it: both through these functions.
#   <!-- triage-alert: ServiceDown target=job=orders -->     <!-- triage-alert: SomeAlert -->
triage_marker() { # triage_marker <alert> [target]
  if [[ -n "${2:-}" ]]; then
    printf '<!-- triage-alert: %s target=%s -->' "$1" "$2"
  else
    printf '<!-- triage-alert: %s -->' "$1"
  fi
}
# The marker line of an issue body (stdin), without the comment delimiters; empty when there is none.
triage_marker_text() { sed -n 's/^<!-- triage-alert: \(.*\) -->$/\1/p' | head -1; }
# The alert's name: what comes before the first space.
triage_marker_alert() { triage_marker_text | sed 's/ .*//'; }
# The target (label=value,...): everything after " target="; empty when the alert has none.
triage_marker_target() { triage_marker_text | sed -n 's/^[^ ]* target=//p'; }

# The auditor's verdict comment: audit.sh writes it, platform/audit/verdict.sh reads it, both through
# these functions, so a change of wording cannot make the check read every verdict as missing.
#   **Evidence audit** `<run>` of the head commit `<7 characters>`      (first line)
#   PASS <n>, FAIL <n>, NOT-EVIDENCE <n>.                               (a line of its own)
audit_head_line() { # audit_head_line <run id> <sha7>
  printf '**Evidence audit** `%s` of the head commit `%s`' "$1" "$2"
}
audit_counts_line() { # audit_counts_line <pass> <fail> <not-evidence>
  printf 'PASS %s, FAIL %s, NOT-EVIDENCE %s.' "$1" "$2" "$3"
}
# Reads a comment body (stdin). Prints "<sha7><TAB><pass><TAB><fail><TAB><not-evidence>" when the first
# line is exactly the head line and a line of the body is exactly the counts line (the last such line
# wins; a line quoted inside a table row or a reason is never exactly that line); prints nothing otherwise.
audit_parse_verdict() {
  local body first sha counts
  body="$(cat)"
  first="${body%%$'\n'*}"
  [[ "$first" =~ ^\*\*Evidence\ audit\*\*\ \`[^\`]+\`\ of\ the\ head\ commit\ \`([^\`]+)\`$ ]] || return 0
  sha="${BASH_REMATCH[1]}"
  counts="$(grep -E '^PASS [0-9]+, FAIL [0-9]+, NOT-EVIDENCE [0-9]+\.$' <<<"$body" | tail -1 || true)"
  [[ -n "$counts" ]] || return 0
  [[ "$counts" =~ ^PASS\ ([0-9]+),\ FAIL\ ([0-9]+),\ NOT-EVIDENCE\ ([0-9]+)\.$ ]] || return 0
  printf '%s\t%s\t%s\t%s\n' "$sha" "${BASH_REMATCH[1]}" "${BASH_REMATCH[2]}" "${BASH_REMATCH[3]}"
}

# The kill switch comes before anything else: no worktree, no branch, no runner.
# Either place can pause agents; neither can override the other. An unset
# variable means on; one that cannot be read means off.
agent_kill_switch() {
  local name out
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
}

# The agent runs with a scrubbed environment: no GitHub token or config, no
# SSH agent, no git credential helper, and git refuses to push anywhere.
# Sets the array agent_env; run it as: "${agent_env[@]}" bash <runner>.
agent_scrubbed_env() {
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
}
