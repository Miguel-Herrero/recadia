#!/usr/bin/env bash
# Checks the conventions of the evidence scripts (docs/playbook/evidence.md):
#   id          the file name is <id>.sh with id made of [a-z0-9-], starting with a letter or digit
#   executable  the script has the executable bit
#   ac-comment  a "# AC:" comment with some text sits in the first five lines
# The runners (run.sh, from-pr.sh) are exempt. Subdirectories (testdata) are not scanned.
# Usage: scripts/evidence-lint.sh [dir]   (default: scripts/evidence)
set -uo pipefail
dir="${1:-$(cd "$(dirname "$0")" && pwd)/evidence}"
[[ -d "$dir" ]] || { echo "evidence-lint: no such directory: $dir" >&2; exit 2; }

fail=0
count=0
report() { echo "evidence-lint: $1: $2 [$3]"; fail=1; }

for f in "$dir"/*; do
  [[ -f "$f" ]] || continue
  name=$(basename "$f")
  case "$name" in run.sh | from-pr.sh) continue ;; esac
  count=$((count + 1))
  if [[ ! "$name" =~ ^[a-z0-9][a-z0-9-]*\.sh$ ]]; then
    report "$name" "file name is not <id>.sh with an id of lowercase letters, digits and dashes" id
  fi
  [[ -x "$f" ]] || report "$name" "not executable (chmod +x)" executable
  head -n 5 "$f" | grep -Eq '^# AC: *[^ ]' ||
    report "$name" "no '# AC: <what it proves>' comment in the first five lines" ac-comment
done

if [[ $fail -ne 0 ]]; then exit 1; fi
echo "evidence-lint: $count evidence scripts follow the conventions"
