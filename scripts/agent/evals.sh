#!/usr/bin/env bash
# The auditor's evals (agents/auditor/evals/): cases from this repository's history with a
# known right answer. Usage: make agent-evals [RUNNER=claude-code] [MODEL=<id>]
#   scripts/agent/evals.sh           run the auditor on every case and report its score
#   scripts/agent/evals.sh --check   no model: check that the cases are well formed and that
#                                    each case's evidence behaves as its expected verdict needs
#
# A case is a directory with:
#   case.json  {"title", "base", "head", "patch"?, "expect": ["PASS"|"FAIL"|"NOT-EVIDENCE", ...]}
#              base and head are commits of this repository; the optional patch (a file next to
#              case.json) is applied on top of head and committed, to make a change whose
#              evidence fails or proves nothing out of a real one.
#   issue.md   the issue as the auditor sees it: acceptance criteria and their evidence
# expect has one verdict per acceptance criterion, in order.
# EVALS_DIR points to other cases (used by the evidence for this script).
set -euo pipefail
root="$(git rev-parse --show-toplevel)"
dir="${EVALS_DIR:-$root/agents/auditor/evals}"
here="$(dirname "${BASH_SOURCE[0]}")"
mode=run
[[ "${1:-}" != --check ]] || mode=check

cases=()
for c in "$dir"/*/; do [[ -f "${c}case.json" ]] && cases+=("${c%/}"); done
[[ "${#cases[@]}" -gt 0 ]] || { echo "no eval cases in $dir" >&2; exit 2; }

verdict_word='^(PASS|FAIL|NOT-EVIDENCE)$'
problems=0
bad() { echo "  FAILED: $*"; problems=$((problems + 1)); }

if [[ "$mode" == check ]]; then
  seen=""
  for c in "${cases[@]}"; do
    name="$(basename "$c")"
    echo "case $name: $(jq -r .title "$c/case.json")"
    [[ -f "$c/issue.md" ]] || { bad "no issue.md"; continue; }
    want="$(jq -r '.expect[]?' "$c/case.json")"
    n_criteria="$(grep -cE '^- \[[ xX]\] ' "$c/issue.md" || true)"
    [[ "$(wc -l <<<"$want" | tr -d ' ')" -eq "$n_criteria" && "$n_criteria" -gt 0 ]] || { bad "expect must have one verdict per criterion ($n_criteria)"; continue; }
    while read -r v; do [[ "$v" =~ $verdict_word ]] || bad "unknown verdict '$v'"; done <<<"$want"
    seen="$seen"$'\n'"$want"
    head_sha="$(git -C "$root" rev-parse --verify --quiet "$(jq -r .head "$c/case.json")^{commit}")" || { bad "head is not a commit of this repository"; continue; }
    git -C "$root" rev-parse --verify --quiet "$(jq -r .base "$c/case.json")^{commit}" >/dev/null || { bad "base is not a commit of this repository"; continue; }
    wt="$(mktemp -d)"
    git -C "$root" worktree add --quiet --detach "$wt/w" "$head_sha"
    patch="$(jq -r '.patch // empty' "$c/case.json")"
    if [[ -n "$patch" ]]; then
      git -C "$wt/w" apply "$c/$patch" || { bad "the patch $patch does not apply to ${head_sha:0:7}"; git -C "$root" worktree remove --force "$wt/w"; rm -rf "$wt"; continue; }
    fi
    failed=0
    for id in $(grep -oE 'make evidence AC=[a-z0-9][a-z0-9-]*' "$c/issue.md" | sed 's/.*AC=//' | sort -u); do
      if (cd "$wt/w" && make --no-print-directory evidence AC="$id" >"$wt/$id.log" 2>&1); then
        echo "  evidence $id: passes"
      else
        echo "  evidence $id: fails"; failed=1
      fi
    done
    if grep -qx FAIL <<<"$want"; then
      [[ "$failed" -eq 1 ]] || bad "a FAIL case whose evidence passes"
    else
      [[ "$failed" -eq 0 ]] || bad "the evidence fails but no criterion is expected to FAIL"
    fi
    git -C "$root" worktree remove --force "$wt/w"
    rm -rf "$wt"
  done
  for v in PASS FAIL NOT-EVIDENCE; do
    grep -qx "$v" <<<"$seen" || bad "no case expects $v"
  done
  [[ "$problems" -eq 0 ]] || exit 1
  echo "evals: ${#cases[@]} cases, each verdict covered, evidence behaves as expected"
  exit 0
fi

right=0 total=0 right_cases=0
for c in "${cases[@]}"; do
  name="$(basename "$c")"
  status=0
  got="$("$here/audit.sh" --case "$c" 2>"${TMPDIR:-/tmp}/audit-eval-$name.log")" || status=$?
  n=0 case_ok=1
  while read -r want; do
    n=$((n + 1)) total=$((total + 1))
    have="$(awk -F'\t' -v n="$n" '$1 == n { print $2 }' <<<"$got")"
    if [[ "$have" == "$want" ]]; then right=$((right + 1)); mark=ok; else case_ok=0; mark=MISS; fi
    printf '  %-28s criterion %s: expected %-12s got %-12s %s\n' "$name" "$n" "$want" "${have:-(no verdict)}" "$mark"
  done < <(jq -r '.expect[]' "$c/case.json")
  [[ "$case_ok" -eq 0 ]] || right_cases=$((right_cases + 1))
  [[ "$status" -eq 0 ]] || echo "  $name: the auditor stopped (exit $status): see ${TMPDIR:-/tmp}/audit-eval-$name.log"
done
echo "auditor score: $right/$total criteria right ($right_cases/${#cases[@]} cases)"
[[ "$right" -eq "$total" ]]
