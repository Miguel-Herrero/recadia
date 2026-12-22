#!/usr/bin/env bash
# Publishes, on every open pull request, a check run "auditor-verdict" on its head commit: whether the
# auditor checked that exact commit, and what it found. Used by .github/workflows/audit-check.yml.
# Usage: platform/audit/publish.sh        (needs GH_REPO=<owner>/<repo>; GH_TOKEN with checks: write)
#   AUDIT_GH overrides the gh command (the evidence uses a stub).
#
# It only warns. The conclusion is never `failure`, `action_required` or `cancelled`, so it cannot
# block a merge, whatever the branch protection asks for:
#   pass     -> success   (a verdict for the head commit with no FAIL)
#   missing  -> neutral   (no usable verdict for the head commit)
#   fail     -> neutral   (a verdict with at least one FAIL)
#   na       -> skipped   (not a risk:high pull request from a builder's branch)
# The rule for what is a verdict lives in verdict.sh. Pull requests are read through `gh`, never from
# the pull request's own code, and no number from an event is trusted: it goes over the open ones.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
gh_cmd="${AUDIT_GH:-gh}"
repo="${GH_REPO:?GH_REPO=<owner>/<repo> is required}"

# conclusion_of <state>
conclusion_of() {
  case "$1" in
    pass) echo success ;;
    missing | fail) echo neutral ;;
    *) echo skipped ;;
  esac
}

prs="$("$gh_cmd" pr list --state open --limit 100 --json number,headRefName,headRefOid,labels,comments)"
while IFS= read -r pr; do
  [[ -n "$pr" ]] || continue
  line="$("$here/verdict.sh" <<<"$pr")"
  IFS=$'\t' read -r state title text <<<"$line"
  conclusion="$(conclusion_of "$state")"
  sha="$(jq -r .headRefOid <<<"$pr")"
  n="$(jq -r .number <<<"$pr")"
  echo "audit: #$n $state ($conclusion): $title"
  jq -n --arg sha "$sha" --arg conclusion "$conclusion" --arg title "$title" \
    --arg summary "$text. This check only warns; it never blocks the merge." \
    '{name: "auditor-verdict", head_sha: $sha, status: "completed", conclusion: $conclusion,
      output: {title: $title, summary: $summary}}' |
    "$gh_cmd" api "repos/$repo/check-runs" --method POST --input - >/dev/null
done < <(jq -c '.[]' <<<"$prs")
