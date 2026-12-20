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
  "pr create")
    cp "$(body_file "$@")" "$GH_STUB_DIR/pr-body.md"
    echo "https://example.invalid/pull/900" ;;
  "pr comment") cp "$(body_file "$@")" "$GH_STUB_DIR/pr-comment.md" ;;
  "issue comment") cp "$(body_file "$@")" "$GH_STUB_DIR/issue-comment.md" ;;
  *) echo "gh stub: unexpected call: $*" >&2; exit 64 ;;
esac
