#!/usr/bin/env bash
# Runs every `make evidence AC=<id>` written in a pull request description,
# prints a summary and appends it, with each output, to $GITHUB_STEP_SUMMARY.
# The description comes from $PR_BODY. A script whose header says
# "# evidence-runs-in: <workflow>" needs that workflow's context (a pushed
# image, a registry digest) and is reported as skipped, not run.
# Exits non-zero if any listed evidence fails or does not exist.
set -uo pipefail
root="$(cd "$(dirname "$0")/../.." && pwd)"
scripts="${EVIDENCE_SCRIPTS:-$root/scripts/evidence}"
summary="${GITHUB_STEP_SUMMARY:-/dev/null}"

mapfile -t ids < <(grep -oE 'make evidence AC=[a-z0-9][a-z0-9-]*' <<<"${PR_BODY:-}" | sed 's/.*AC=//' | awk '!seen[$0]++')

{
  echo "## Evidence listed in the PR description"
  echo
} >>"$summary"
if [[ ${#ids[@]} -eq 0 ]]; then
  echo "no evidence commands in the PR description"
  echo "No \`make evidence AC=<id>\` in the description." >>"$summary"
  exit 0
fi

failed=0
rows=()
for id in "${ids[@]}"; do
  script="$scripts/$id.sh"
  if [[ ! -x "$script" ]]; then
    result="FAIL: no such script"
    failed=1
  elif where=$(sed -n 's/^# evidence-runs-in: *//p' "$script" | head -1) && [[ -n "$where" ]]; then
    result="SKIP: runs in the $where workflow"
  else
    echo "::group::$id"
    # The same command as locally, so CI and a laptop run evidence the same way.
    make --no-print-directory -C "$root" evidence AC="$id"
    status=$?
    echo "::endgroup::"
    if [[ $status -eq 0 ]]; then result="PASS"; else result="FAIL (exit $status)"; failed=1; fi
  fi
  echo "$id: $result"
  rows+=("| \`$id\` | $result |")
done

{
  echo "| Evidence | Result |"
  echo "|---|---|"
  printf '%s\n' "${rows[@]}"
  echo
  for id in "${ids[@]}"; do
    [[ -f "$root/.evidence/$id.txt" ]] || continue
    echo "<details><summary>$id</summary>"
    echo
    echo '```'
    cat "$root/.evidence/$id.txt"
    echo '```'
    echo "</details>"
  done
} >>"$summary"
exit "$failed"
