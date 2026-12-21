#!/usr/bin/env bash
# Stands in for gh in the runner evidence. Logs every call to $GH_STUB_DIR/calls
# and keeps what would have been posted. Issues come from testdata/issues/<n>.json.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
echo "gh $*" >>"$GH_STUB_DIR/calls"
body_file() { local prev=""; for a in "$@"; do [[ "$prev" == --body-file ]] && echo "$a"; prev="$a"; done; }
case "$1 $2" in
  "variable get")
    var="GH_STUB_VAR_$3"
    if [[ -n "${GH_STUB_UNREADABLE:-}" ]]; then echo "HTTP 401: Bad credentials" >&2; exit 1; fi
    if [[ -n "${!var:-}" ]]; then echo "${!var}"; else echo "variable $3 was not found" >&2; exit 1; fi ;;
  "issue view") cat "$here/issues/$3.json" ;;
  "pr list") echo "${GH_STUB_OPEN_PR:-}" ;;
  "pr view")
    jq -n --arg head "$GH_STUB_PR_HEAD" --argjson n "$3" '{number: $n, state: "OPEN", headRefName: $head,
      url: "https://example.invalid/pull/\($n)", body: ($ENV.GH_STUB_PR_BODY // "## What and why\nFirst version."),
      baseRefName: "main", closingIssuesReferences: [{number: ($ENV.GH_STUB_PR_ISSUE // "105" | tonumber)}],
      comments: [{author: {login: "reviewer"}, body: "Please also cover the empty case."},
                 {author: {login: "runner"}, body: "**Agent run** `x`"}]}' ;;
  "run list") echo "${GH_STUB_FAILED_RUN:-}" ;;
  "run view") printf 'dashboard\tCheck\t2026-01-01T00:00:00Z   Oldest unpublished outbox entry: 0 series (no series)\ndashboard\tCheck\t2026-01-01T00:00:01Z FAIL: m0-dashboard-provisioned (exit 1)\n' ;;
  "pr edit") cp "$(body_file "$@")" "$GH_STUB_DIR/pr-edit-body.md" ;;
  "pr create")
    cp "$(body_file "$@")" "$GH_STUB_DIR/pr-body.md"
    echo "https://example.invalid/pull/900" ;;
  "pr comment")
    cp "$(body_file "$@")" "$GH_STUB_DIR/pr-comment.md"
    cat "$(body_file "$@")" >>"$GH_STUB_DIR/pr-comments-all.md" ;;
  "issue comment") cp "$(body_file "$@")" "$GH_STUB_DIR/issue-comment.md" ;;
  *) echo "gh stub: unexpected call: $*" >&2; exit 64 ;;
esac
