# shellcheck shell=bash disable=SC2034
# Sourced by the runner evidence: a throwaway repository with its own bare
# "origin", the gh stub and the fake runner, so no evidence touches GitHub or
# spends a model call. Defines run_agent <issue> and the paths below.
set -euo pipefail
repo="$PWD"
# This sandbox pushes only to its own bare "origin". When the evidence itself runs inside an
# agent (whose git config refuses every push), that must not break the sandbox's own pushes.
unset GIT_CONFIG_COUNT GIT_CONFIG_KEY_0 GIT_CONFIG_VALUE_0 GIT_CONFIG_KEY_1 GIT_CONFIG_VALUE_1 GIT_CONFIG_KEY_2 GIT_CONFIG_VALUE_2
sandbox="$(mktemp -d)"
trap 'rm -rf "$sandbox"' EXIT
export GH_STUB_DIR="$sandbox/gh"
mkdir -p "$GH_STUB_DIR"
git init --quiet -b main "$sandbox/seed"
git -C "$sandbox/seed" -c user.name=seed -c user.email=seed@example.invalid commit --quiet --allow-empty -m "chore: seed"
git clone --quiet --bare "$sandbox/seed" "$sandbox/origin.git"
git clone --quiet "$sandbox/origin.git" "$sandbox/work"
work="$sandbox/work"
git -C "$work" config user.name "Evidence"
git -C "$work" config user.email "evidence@example.invalid"
mkdir -p "$work/scripts/agent" "$work/agents"
cp "$repo/scripts/agent/run.sh" "$repo/scripts/agent/lib.sh" "$repo/scripts/agent/refusal-hint.sh" "$repo/scripts/agent/audit.sh" "$repo/scripts/agent/evals.sh" "$repo/scripts/agent/triage.sh" "$work/scripts/agent/"
cp -R "$repo/agents/builder" "$repo/agents/auditor" "$repo/agents/triage" "$repo/agents/fixer" "$work/agents/"
printf '.agent-runs/\n.worktrees/\n' >"$work/.gitignore"
git -C "$work" add -A && git -C "$work" commit --quiet -m "chore: runner" && git -C "$work" push --quiet origin main
make --no-print-directory "$repo/bin/agentcontract" >/dev/null
export AGENT_GH="$repo/scripts/agent/testdata/gh-stub.sh"
export AGENT_RUNNERS="$repo/scripts/agent/testdata/runners"
export AGENTCONTRACT="$repo/bin/agentcontract"
export RUNNER=fake
unset AGENT_TRIAGE_ENABLED GH_STUB_VAR_AGENT_TRIAGE_ENABLED TRIAGE_ALERTS_FILE TRIAGE_INJECT
unset GH_STUB_ISSUES_DIR AGENT_FIXER_ENABLED GH_STUB_VAR_AGENT_FIXER_ENABLED
unset AGENTS_ENABLED AGENT_BUILDER_ENABLED AGENT_AUDITOR_ENABLEDGH_STUB_VAR_AGENT_AUDITOR_ENABLEDGH_STUB_VAR_AGENTS_ENABLED GH_STUB_VAR_AGENT_BUILDER_ENABLED GH_STUB_UNREADABLE

run_agent() { # run_agent <issue>; sets $status and $out
  status=0
  out="$(cd "$work" && scripts/agent/run.sh "$1" 2>&1)" || status=$?
}

run_triage() { # run_triage <alert> [args...]; sets $status and $out (stderr and stdout together)
  status=0
  out="$(cd "$work" && scripts/agent/triage.sh "$@" 2>&1)" || status=$?
}

run_audit() { # run_audit <pr>; sets $status and $out
  status=0
  out="$(cd "$work" && scripts/agent/audit.sh "$1" 2>&1)" || status=$?
}
