#!/usr/bin/env bash
# Checks the "Not verified" section of a pull request description: every item
# must say where it goes, after an arrow:
#   → #123          an issue that tracks it
#   → ADR 0013      an ADR, or → docs/<path>.md, that records it as a known limit
#   → accepted      the reviewer accepts it as it is
# Anything else ("→ needs a decision", no arrow) is unresolved. Reads the
# description from PR_BODY, or from the file given as $1.
# Exit 0: no section, or every item resolved. Exit 1: unresolved items.
set -euo pipefail
body="${PR_BODY-}"
[[ $# -eq 0 ]] || body="$(cat "$1")"

items="$(awk '
  BEGIN { IGNORECASE = 1 }
  function flush() { if (item != "") { print item; item = "" } }
  /^[[:space:]]*(#+[[:space:]]*|\*\*)[Nn]ot verified/ { flush(); in_section = 1; next }
  in_section && /^[[:space:]]*(#|\*\*)/ { flush(); in_section = 0; next }
  in_section && /^[-*] / { flush(); item = substr($0, 3); next }
  in_section && /^[[:space:]]+[^[:space:]]/ && item != "" { sub(/^[[:space:]]+/, " "); item = item $0; next }
  in_section && /^[[:space:]]*$/ { flush(); next }
  END { flush() }
' <<<"$body")"

if [[ -z "$items" ]]; then
  echo "not-verified: no \"Not verified\" items"
  exit 0
fi
unresolved=0
target='→[[:space:]]*(#[0-9]+|ADR[[:space:]]+[0-9]{4}|docs/[^[:space:]]+\.md|accepted)'
while IFS= read -r item; do
  short="$(cut -c1-90 <<<"$item")"
  if grep -Eiq "$target" <<<"$item"; then
    echo "  resolved:   $short… $(grep -Eio "$target" <<<"$item" | tail -1)"
  else
    echo "  UNRESOLVED: $short…"
    unresolved=$((unresolved + 1))
  fi
done <<<"$items"
if [[ $unresolved -gt 0 ]]; then
  echo "not-verified: $unresolved item(s) say nothing about where they go (→ #issue, → ADR NNNN, → docs/....md or → accepted)"
  exit 1
fi
echo "not-verified: every item says where it goes"
