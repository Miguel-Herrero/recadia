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
  "issue view")
    # An evidence may generate its own issue (GH_STUB_ISSUES_DIR) when the fixture needs a value of the sandbox.
    if [[ -f "${GH_STUB_ISSUES_DIR:-/nonexistent}/$3.json" ]]; then cat "$GH_STUB_ISSUES_DIR/$3.json"; else cat "$here/issues/$3.json"; fi ;;
  "pr list")
    # An evidence may hand it the whole list (as `gh pr list --json ...` returns it).
    if [[ -n "${GH_STUB_PR_LIST_FILE:-}" ]]; then cat "$GH_STUB_PR_LIST_FILE"; exit 0; fi
    echo "${GH_STUB_OPEN_PR:-}"
    # The pull requests this stub opened are open too; the caller's --jq filter is applied to them, as gh would.
    if [[ -s "$GH_STUB_DIR/open-prs.json" ]]; then
      jqf="" prev=""
      for a in "$@"; do [[ "$prev" == --jq ]] && jqf="$a"; prev="$a"; done
      jq -r "${jqf:-.[].url}" "$GH_STUB_DIR/open-prs.json"
    fi ;;
  "pr view")
    jq -n --arg head "$GH_STUB_PR_HEAD" --argjson n "$3" '{number: $n, state: "OPEN", headRefName: $head,
      url: "https://example.invalid/pull/\($n)", body: ($ENV.GH_STUB_PR_BODY // "## What and why\nFirst version."),
      baseRefName: "main", closingIssuesReferences: (if $ENV.GH_STUB_PR_ISSUE == "none" then [] else [{number: ($ENV.GH_STUB_PR_ISSUE // "105" | tonumber)}] end),
      comments: [{author: {login: "reviewer"}, body: "Please also cover the empty case."},
                 {author: {login: "runner"}, body: "**Agent run** `x`"}]}' ;;
  "api repos/"*)
    # Keeps the JSON body (--input -) of each call, one compact line each, and the endpoint.
    echo "$2" >>"$GH_STUB_DIR/api-endpoints.txt"
    jq -c . >>"$GH_STUB_DIR/api-bodies.jsonl" ;;
  "run list") echo "${GH_STUB_FAILED_RUN:-}" ;;
  "run view") printf 'dashboard\tCheck\t2026-01-01T00:00:00Z   Oldest unpublished outbox entry: 0 series (no series)\ndashboard\tCheck\t2026-01-01T00:00:01Z FAIL: m0-dashboard-provisioned (exit 1)\n' ;;
  "pr edit") cp "$(body_file "$@")" "$GH_STUB_DIR/pr-edit-body.md" ;;
  "pr create")
    cp "$(body_file "$@")" "$GH_STUB_DIR/pr-body.md"
    if [[ -n "${GH_STUB_TRACK_PRS:-}" ]]; then # opt in: most evidence reruns an issue and expects no open PR
      [[ -s "$GH_STUB_DIR/open-prs.json" ]] || echo '[]' >"$GH_STUB_DIR/open-prs.json"
      jq --rawfile body "$GH_STUB_DIR/pr-body.md" '. + [{url: "https://example.invalid/pull/900", body: $body}]' \
        "$GH_STUB_DIR/open-prs.json" >"$GH_STUB_DIR/open-prs.tmp"
      mv "$GH_STUB_DIR/open-prs.tmp" "$GH_STUB_DIR/open-prs.json"
    fi
    echo "https://example.invalid/pull/900" ;;
  "pr comment")
    cp "$(body_file "$@")" "$GH_STUB_DIR/pr-comment.md"
    cat "$(body_file "$@")" >>"$GH_STUB_DIR/pr-comments-all.md" ;;
  "issue comment")
    cp "$(body_file "$@")" "$GH_STUB_DIR/issue-comment.md"
    printf 'on #%s:\n' "$3" >>"$GH_STUB_DIR/issue-comments-all.md"
    cat "$(body_file "$@")" >>"$GH_STUB_DIR/issue-comments-all.md" ;;
  "issue list")
    # The incident issues "opened" so far by this stub (see "issue create").
    if [[ -s "$GH_STUB_DIR/open-issues.json" ]]; then cat "$GH_STUB_DIR/open-issues.json"; else echo '[]'; fi ;;
  "issue create")
    file="$(body_file "$@")"
    title="" labels=""
    while [[ $# -gt 0 ]]; do
      case "$1" in --title) title="$2"; shift ;; --label) labels+="${labels:+,}$2"; shift ;; esac
      shift
    done
    [[ -s "$GH_STUB_DIR/open-issues.json" ]] || echo '[]' >"$GH_STUB_DIR/open-issues.json"
    n=$(( $(jq 'length' "$GH_STUB_DIR/open-issues.json") + 900 ))
    cp "$file" "$GH_STUB_DIR/issue-create-body.md"
    echo "$title" >"$GH_STUB_DIR/issue-create-title.txt"
    echo "$labels" >"$GH_STUB_DIR/issue-create-labels.txt"
    jq --argjson n "$n" --rawfile body "$file" '. + [{number: $n, url: "https://example.invalid/issues/\($n)", body: $body}]' \
      "$GH_STUB_DIR/open-issues.json" >"$GH_STUB_DIR/open-issues.tmp"
    mv "$GH_STUB_DIR/open-issues.tmp" "$GH_STUB_DIR/open-issues.json"
    echo "https://example.invalid/issues/$n" ;;
  *) echo "gh stub: unexpected call: $*" >&2; exit 64 ;;
esac
