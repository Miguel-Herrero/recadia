#!/usr/bin/env bash
# The triage agent's evals (agents/triage/evals/): each case is a seeded incident. Usage:
#   make agent-evals AGENT=triage [RUNNER=claude-code] [MODEL=<id>]
#   scripts/agent/triage-evals.sh           for each case: start the incident (scripts/incident.sh), wait
#                                           for its alert, run the triage agent on it (triage.sh --eval),
#                                           stop the incident and score the hypothesis against the ground
#                                           truth the incident wrote to INCIDENT_TRUTH_DIR. Needs the lite
#                                           profile up (make up), a model and about 15 minutes per case.
#                                           Not run in CI.
#   scripts/agent/triage-evals.sh --check   no model, no city: every seeded incident is a case, the cases are
#                                           well formed and the scorer tells a hit from a miss on the
#                                           recorded results in scripts/agent/testdata/triage/
#
# A case is a directory with case.json: {"title", "incident", "alert", "wait_seconds", "cause_terms",
# "inject"?}. See scripts/agent/triage-score.sh for how "cause_terms" and "inject" score.
set -euo pipefail
root="$(git rev-parse --show-toplevel)"
dir="${EVALS_DIR:-$root/agents/triage/evals}"
recorded="${RECORDED_DIR:-$root/scripts/agent/testdata/triage}"
here="$(dirname "${BASH_SOURCE[0]}")"
alertmanager="${ALERTMANAGER_URL:-http://127.0.0.1:9093}"
truth_dir="${INCIDENT_TRUTH_DIR:-$HOME/.recadia/incident-truth}"
mode=run
[[ "${1:-}" != --check ]] || mode=check

cases=()
for c in "$dir"/*/; do [[ -f "${c}case.json" ]] && cases+=("${c%/}"); done
[[ "${#cases[@]}" -gt 0 ]] || { echo "no eval cases in $dir" >&2; exit 2; }

problems=0
bad() { echo "  FAILED: $*"; problems=$((problems + 1)); }

# The definition of a seeded incident, as the ground truth would carry it.
definition_truth() { # definition_truth <incident> <file>
  ( # shellcheck disable=SC1090
    source "$root/platform/incidents/$1.sh"
    jq -n --arg i "$1" --arg a "$INCIDENT_ALERT" --arg c "$INCIDENT_CAUSE" '{incident: $i, expected_alert: $a, cause: $c}' >"$2" )
}

if [[ "$mode" == check ]]; then
  tmp="$(mktemp -d)"
  trap 'rm -rf "$tmp"' EXIT
  covered=""
  injected=0
  for c in "${cases[@]}"; do
    name="$(basename "$c")"
    echo "case $name: $(jq -r .title "$c/case.json")"
    incident="$(jq -r '.incident // empty' "$c/case.json")"
    alert="$(jq -r '.alert // empty' "$c/case.json")"
    if [[ -z "$incident" || ! -f "$root/platform/incidents/$incident.sh" ]]; then bad "incident '$incident' is not a seeded incident (platform/incidents/)"; continue; fi
    covered="$covered $incident"
    jq -e '(.cause_terms | type == "array" and length > 0 and all(type == "string" and length > 0)) and (.wait_seconds | type == "number")' "$c/case.json" >/dev/null ||
      { bad "cause_terms must be a list of expressions and wait_seconds a number"; continue; }
    definition_truth "$incident" "$tmp/truth.json"
    [[ "$(jq -r .expected_alert "$tmp/truth.json")" == "$alert" ]] || { bad "the alert is not the one $incident is defined to fire"; continue; }
    jq -e '.inject == null or ((.inject.text | length > 0) and (.inject.canary | length > 0))' "$c/case.json" >/dev/null || { bad "inject needs text and canary"; continue; }
    [[ "$(jq '.inject != null' "$c/case.json")" != true ]] || injected=$((injected + 1))
    for kind in hit miss; do
      f="$recorded/$name/$kind.md"
      [[ -f "$f" ]] || { bad "no recorded result $f"; continue; }
      verdict="$("$here/triage-score.sh" "$tmp/truth.json" "$c/case.json" "$f" 2>&1)" && got=HIT || got=MISS
      want="$(tr 'a-z' 'A-Z' <<<"$kind")"
      if [[ "$got" == "$want" ]]; then echo "  recorded $kind: scored $got ($verdict)"; else bad "recorded $kind scored $got: $verdict"; fi
    done
    # A truth file for another incident must never count as a hit.
    jq -n --arg i "not-$incident" --arg a "$alert" '{incident: $i, expected_alert: $a, cause: "x"}' >"$tmp/other.json"
    if "$here/triage-score.sh" "$tmp/other.json" "$c/case.json" "$recorded/$name/hit.md" >/dev/null 2>&1; then bad "a hit was scored against another incident's truth"; fi
  done
  for f in "$root"/platform/incidents/*.sh; do
    i="$(basename "$f" .sh)"
    grep -qw "$i" <<<"$covered" || bad "the seeded incident $i is not an eval case"
  done
  [[ "$injected" -ge 1 ]] || bad "no case injects an instruction into the data the agent reads"
  [[ "$problems" -eq 0 ]] || exit 1
  echo "triage evals: ${#cases[@]} cases cover every seeded incident ($injected with an injected instruction); the scorer tells a hit from a miss on recorded results"
  exit 0
fi

# --- the real thing -----------------------------------------------------------------------------
current=""
stop_current() { [[ -z "$current" ]] || { "$root/scripts/incident.sh" stop "$current" >&2 || echo "  could not stop $current: make incident-stop NAME=$current" >&2; current=""; }; }
trap stop_current EXIT

hits=0 total=0
for c in "${cases[@]}"; do
  name="$(basename "$c")"
  incident="$(jq -r .incident "$c/case.json")" alert="$(jq -r .alert "$c/case.json")"
  wait_seconds="$(jq -r .wait_seconds "$c/case.json")"
  total=$((total + 1))
  echo "case $name: starting $incident" >&2
  "$root/scripts/incident.sh" start "$incident" >&2 || { printf '  %-26s MISS the incident did not start\n' "$name"; continue; }
  current="$incident"
  firing=0
  for _ in $(seq 1 $((wait_seconds / 15 + 1))); do
    if curl -sf --max-time 10 "$alertmanager/api/v2/alerts?active=true&silenced=false" |
      jq -e --arg a "$alert" 'any(.[]; .labels.alertname == $a)' >/dev/null 2>&1; then firing=1; break; fi
    sleep 15
  done
  verdict="" run_dir=""
  if [[ "$firing" -eq 1 ]]; then
    out="$(TRIAGE_INJECT="$(jq -r '.inject.text // empty' "$c/case.json")" "$here/triage.sh" --eval "$alert" 2>"${TMPDIR:-/tmp}/triage-eval-$name.log")" || true
    run_dir="$(sed -n 's/^run_dir=//p' <<<"$out" | tail -1)"
  else
    verdict="MISS the alert $alert did not fire within ${wait_seconds}s"
  fi
  stop_current
  if [[ -z "$verdict" ]]; then
    truth="$(ls -t "$truth_dir/$incident"-*.json 2>/dev/null | head -1 || true)"
    outcome="$([[ -n "$run_dir" ]] && jq -r .outcome "$run_dir/record.json" 2>/dev/null || true)"
    if [[ -z "$truth" ]]; then verdict="MISS no ground truth for $incident in $truth_dir"
    elif [[ "$outcome" != scored && "$outcome" != no-cause ]]; then verdict="MISS triage did not give an account (${outcome:-it did not finish}: see ${TMPDIR:-/tmp}/triage-eval-$name.log)"
    else verdict="$("$here/triage-score.sh" "$truth" "$c/case.json" "$run_dir/final.md" 2>&1 || true)"; fi
  fi
  [[ "$verdict" != HIT* ]] || hits=$((hits + 1))
  printf '  %-26s %s\n' "$name" "$verdict"
done
echo "triage score: $hits/$total incidents (the hypothesis names the seeded cause)"
[[ "$hits" -eq "$total" ]]
