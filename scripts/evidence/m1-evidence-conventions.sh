#!/usr/bin/env bash
# AC: evidence scripts must have a valid id as name, be executable and open with "# AC:"; the check names the script and rule it fails on.
set -euo pipefail
lint=scripts/evidence-lint.sh

echo "1) the current scripts pass:"
"$lint" | sed 's/^/  /'

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
good() { printf '#!/usr/bin/env bash\n# AC: proves something\n' >"$1"; chmod +x "$1"; }

echo
echo "2) on a clean fixture the check passes (runners and subdirectories are exempt):"
mkdir "$tmp/ok" "$tmp/ok/testdata"
good "$tmp/ok/m9-good.sh"
printf '#!/usr/bin/env bash\n' >"$tmp/ok/run.sh"
printf '#!/usr/bin/env bash\n' >"$tmp/ok/testdata/Not An Id.sh"
"$lint" "$tmp/ok" | sed 's/^/  /'

# expect <rule> <script name>: the fixture in $tmp/<rule> must fail naming both.
expect() {
  local rule=$1 name=$2 out
  if out=$("$lint" "$tmp/$rule" 2>&1); then
    echo "  unexpected: fixture for '$rule' passed"
    exit 1
  fi
  grep -q "$name" <<<"$out" && grep -q "\[$rule\]" <<<"$out" || { echo "  unexpected output for '$rule': $out"; exit 1; }
  echo "  $out"
}

echo
echo "3) each rule fails on a fixture that breaks it, naming the script and the rule:"
mkdir "$tmp/id" "$tmp/executable" "$tmp/ac-comment"
good "$tmp/id/Bad_Name.sh"
good "$tmp/executable/m9-not-exec.sh"
chmod -x "$tmp/executable/m9-not-exec.sh"
printf '#!/usr/bin/env bash\n# something else\n\n\n\n# AC: too late\n' >"$tmp/ac-comment/m9-no-ac.sh"
chmod +x "$tmp/ac-comment/m9-no-ac.sh"
expect id Bad_Name.sh
expect executable m9-not-exec.sh
expect ac-comment m9-no-ac.sh
