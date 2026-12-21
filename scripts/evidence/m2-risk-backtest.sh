#!/usr/bin/env bash
# AC: a backtest over every merged pull request prints the tier and reasons each would have got,
# no pull request that touched a high-risk path comes out below risk:high, and shadow mode and
# what must be true to switch it on are stated in the workflow and in the playbook.
set -euo pipefail
shopt -s nullglob

echo "1) the backtest over every merged pull request:"
out="$(platform/risk/backtest.sh HEAD)"
sed 's/^/  /' <<<"$out"
tally="$(tail -1 <<<"$out")"
n="$(sed -n 's/^tally: \([0-9]*\) pull requests.*/\1/p' <<<"$tally")"
merged="$(git log --first-parent --format=%s HEAD | grep -cE '\(#[0-9]+\)$' || true)"
[[ -n "$n" && "$n" -ge 1 ]] || { echo "FAIL: the backtest classified no pull request"; exit 1; }
# The squash commit with no parent (none today) is the only one a backtest may skip.
[[ "$n" -eq "$merged" ]] || { echo "FAIL: $merged merged pull requests, $n classified"; exit 1; }

echo
echo "2) no pull request that touched a high-risk path is below risk:high"
echo "   (the paths are listed here by hand from docs/playbook/risk-tiers.md, not read from rules.tsv):"
high_paths='^(agents/|scripts/agent/|\.claude/|AGENTS\.md$|CLAUDE\.md$|\.github/|gitops/|platform/alerts/|platform/risk/|platform/atlas/)|(^|/)(migrations|Dockerfile)(/|$)|\.proto$'
bad=0
while read -r sha subject; do
  [[ "$subject" =~ \(#([0-9]+)\)$ ]] || continue
  git rev-parse -q --verify "$sha^" >/dev/null || continue
  names="$(git diff --name-only "$sha^" "$sha")"
  if grep -Eq "$high_paths" <<<"$names"; then
    result="$(platform/risk/classify.sh "$sha^" "$sha")"
    label="$(head -1 <<<"$result")"
    if [[ "$label" == risk:high ]]; then
      echo "  ok    #${BASH_REMATCH[1]} touched a high path: $label"
    else
      echo "  FAIL  #${BASH_REMATCH[1]} touched a high path but is $label"
      bad=1
    fi
  fi
done < <(git log --first-parent --format='%H %s' HEAD)
[[ $bad -eq 0 ]] || exit 1

echo
echo "3) shadow mode is stated in the workflow and in the playbook, with the condition to switch it on:"
grep -q 'SHADOW MODE' .github/workflows/risk.yml || { echo "FAIL: workflow does not say SHADOW MODE"; exit 1; }
echo "  ok    .github/workflows/risk.yml says SHADOW MODE"
grep -q '^## Shadow mode' docs/playbook/risk-tiers.md || { echo "FAIL: playbook has no 'Shadow mode' section"; exit 1; }
grep -q 'To switch it on' docs/playbook/risk-tiers.md || { echo "FAIL: playbook does not say what must be true to switch it on"; exit 1; }
echo "  ok    docs/playbook/risk-tiers.md has a Shadow mode section with the switch-on conditions"
