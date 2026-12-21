#!/usr/bin/env bash
# Runs the classifier over every merged pull request and prints the tier each would have got,
# with the reasons. Pull requests are squash commits whose subject ends in "(#N)".
# Usage: platform/risk/backtest.sh [revision]   (default HEAD; needs full history)
# Output: one block per pull request, "#N <label> <subject>" then its reasons, then a tally.
set -euo pipefail
rev="${1:-HEAD}"
here="$(cd "$(dirname "$0")" && pwd)"
low=0 medium=0 high=0 total=0
while read -r sha subject; do
  [[ "$subject" =~ \(#([0-9]+)\)$ ]] || continue
  number="${BASH_REMATCH[1]}"
  git rev-parse -q --verify "$sha^" >/dev/null || continue # the first commit has nothing to diff against
  out="$("$here/classify.sh" "$sha^" "$sha")"
  label="$(head -1 <<<"$out")"
  echo "#$number $label $subject"
  tail -n +2 <<<"$out" | sed 's/^/    /'
  total=$((total + 1))
  case "$label" in risk:low) low=$((low + 1)) ;; risk:medium) medium=$((medium + 1)) ;; risk:high) high=$((high + 1)) ;; esac
done < <(git log --first-parent --format='%H %s' "$rev")
echo
echo "tally: $total pull requests: $high risk:high, $medium risk:medium, $low risk:low"
