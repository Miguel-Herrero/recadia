#!/usr/bin/env bash
# Applies the risk label to a pull request. Run by .github/workflows/risk-label.yml from a checkout
# of the DEFAULT branch, next to a write token.
# Usage: platform/risk/apply-label.sh <pr-number> <classified-head-sha>   (inside a git repository)
#
# Trust: the label is computed here, by this script and the rules of the default branch, from the
# pull request's head commit fetched as git data. Nothing computed by the pull request's own
# workflow run is believed: the only input from that run is the number, and it must belong to the
# commit the run was triggered for. The classifier only reads git objects, so it is safe to run
# on an untrusted change.
# Uses `gh` (GH_TOKEN, GH_REPO) and `git fetch origin`.
set -euo pipefail
pr="${1:?usage: apply-label.sh <pr-number> <classified-head-sha>}"
run_head="${2:?usage: apply-label.sh <pr-number> <classified-head-sha>}"
here="$(cd "$(dirname "$0")" && pwd)"

[[ "$pr" =~ ^[1-9][0-9]{0,8}$ ]] || { echo "refusing pull request number: not a number"; exit 1; }

# The number must belong to the run that produced it: the pull request's head is the commit that
# run was triggered for. Otherwise a stale or forged number is ignored.
head_sha="$(gh pr view "$pr" --json headRefOid --jq .headRefOid)"
if [[ "$head_sha" != "$run_head" ]]; then
  echo "pull request #$pr head $head_sha is not the classified commit $run_head; nothing to do"
  exit 0
fi
base_sha="$(gh pr view "$pr" --json baseRefOid --jq .baseRefOid)"

# Fetch the head as git data, and check it is the commit we think it is.
git fetch --quiet origin "refs/pull/$pr/head"
[[ "$(git rev-parse FETCH_HEAD)" == "$run_head" ]] || { echo "fetched head is not $run_head"; exit 1; }

out="$("$here/classify.sh" "$base_sha" "$run_head")"
label="$(head -1 <<<"$out")"
echo "$out"

case "$label" in
  risk:low | risk:medium | risk:high) ;;
  *) echo "refusing label: not a risk tier"; exit 1 ;;
esac

# Exactly one risk label: drop the others, then add this one.
for other in risk:low risk:medium risk:high; do
  [[ "$other" == "$label" ]] && continue
  gh pr edit "$pr" --remove-label "$other" >/dev/null 2>&1 || true
done
gh pr edit "$pr" --add-label "$label"
