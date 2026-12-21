#!/usr/bin/env bash
# Classifies a change as risk:low, risk:medium or risk:high (docs/playbook/risk-tiers.md).
# Usage: platform/risk/classify.sh <base> <head>   (run inside a git repository)
# Output: line 1 is the label; then one line per reason, "- [rule-id] why: paths".
#
# It only reads git objects with `git diff` and `git show`: it never executes anything from the
# change, so it is safe to run on an untrusted pull request. The rules are platform/risk/rules.tsv
# (RISK_RULES overrides the path, for tests). Works with bash 3.2.
set -euo pipefail
base="${1:?usage: classify.sh <base> <head>}"
head="${2:?usage: classify.sh <base> <head>}"
rules="${RISK_RULES:-$(cd "$(dirname "$0")" && pwd)/rules.tsv}"
size_limit=400

mb=$(git merge-base "$base" "$head")

# Rules, as parallel arrays.
rclass=() rid=() rre=() rwhy=()
while IFS=$'\t' read -r c i re why; do
  [[ -z "$c" || "$c" == \#* ]] && continue
  rclass+=("$c") rid+=("$i") rre+=("$re") rwhy+=("$why")
done <"$rules"

reasons=""   # tab-separated records: id, why, path
add_reason() { reasons+="$1"$'\t'"$2"$'\t'"$3"$'\n'; }

# Module paths required by a go.mod ($1 = revision, $2 = path); nothing if the file is absent.
modules() {
  git show "$1:$2" 2>/dev/null | awk '
    /^require[ \t]*\(/ { blk = 1; next }
    blk && /^\)/ { blk = 0; next }
    blk && $1 != "" && $1 !~ /^\/\// { print $1; next }
    /^require[ \t]+[^(]/ { print $2 }' | sort -u
}

total=0 counted=0 high=0 other=0 depfiles=0
while IFS=$'\t' read -r -d '' add del path; do
  [[ -z "$path" ]] && continue
  total=$((total + 1))
  [[ "$add" == "-" ]] && add=0
  [[ "$del" == "-" ]] && del=0

  is_high=0 is_low=0 is_uncounted=0
  for n in "${!rid[@]}"; do
    [[ "$path" =~ ${rre[$n]} ]] || continue
    case "${rclass[$n]}" in
      high) if [[ $is_high -eq 0 ]]; then is_high=1; add_reason "${rid[$n]}" "${rwhy[$n]}" "$path"; fi ;;
      low) is_low=1; low_id="${rid[$n]}" ;;
      uncounted) is_uncounted=1 ;;
    esac
  done
  [[ $is_high -eq 1 ]] && high=1
  [[ $is_uncounted -eq 0 ]] && counted=$((counted + add + del))

  case "${path##*/}" in go.mod | go.sum | go.work | go.work.sum) depfiles=$((depfiles + 1)) ;; esac
  if [[ $is_high -eq 0 && $is_low -eq 0 ]]; then other=$((other + 1)); fi

  if [[ "${path##*/}" == go.mod ]]; then
    new=$(comm -13 <(modules "$mb" "$path") <(modules "$head" "$path"))
    if [[ -n "$new" ]]; then
      high=1
      count=$(grep -c . <<<"$new")
      shown=$(head -3 <<<"$new" | tr '\n' ' ')
      more=""
      [[ $count -gt 3 ]] && more=" and $((count - 3)) more"
      add_reason new-dependency "A new module dependency" "$path (${shown% }$more)"
    fi
  fi
done < <(git diff --numstat -z --no-renames --no-ext-diff "$mb" "$head")

if [[ $total -eq 0 ]]; then
  tier=low
  add_reason empty "No file changed" "-"
elif [[ $high -eq 1 ]]; then
  tier=high
elif [[ $depfiles -eq $total ]]; then
  tier=low
  add_reason dependency-bump "Minor or patch bump of existing dependencies, go.mod/go.sum only" "$depfiles file(s)"
elif [[ $other -eq 0 ]]; then
  tier=low
  add_reason low-risk-paths "Every file is documentation, tests or dashboards" "$total file(s)"
else
  tier=medium
  add_reason default "Not high and not low" "$other file(s) outside the low classes"
fi

if [[ $counted -gt $size_limit ]]; then
  case "$tier" in
    low) tier=medium ;;
    medium) tier=high ;;
  esac
  add_reason size "More than $size_limit changed lines (generated files, lockfiles and fixtures excluded) moves the tier up one level" "$counted lines"
fi

echo "risk:$tier"
printf '%s' "$reasons" | awk -F'\t' '
  { if (!($1 in why)) { order[++n] = $1; why[$1] = $2 }
    if (++cnt[$1] <= 3) paths[$1] = paths[$1] (paths[$1] == "" ? "" : ", ") $3 }
  END { for (i = 1; i <= n; i++) { k = order[i]
    more = cnt[k] > 3 ? sprintf(" and %d more", cnt[k] - 3) : ""
    printf "- [%s] %s: %s%s\n", k, why[k], paths[k], more } }'
