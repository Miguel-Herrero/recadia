#!/usr/bin/env bash
# AC: every item under "Not verified" in a PR description says where it goes
# (an issue, an ADR or doc, or accepted by the reviewer); a check names the
# items that do not, and CI runs it on every PR, in shadow mode first.
set -euo pipefail
fixtures=scripts/testdata/not-verified
check() { # check <fixture> <expected exit>
  local got=0 out
  out="$(scripts/not-verified-check.sh "$fixtures/$1.md")" || got=$?
  sed 's/^/  /' <<<"$out"
  [[ "$got" == "$2" ]] || { echo "  FAILED: $1: exit $got, want $2"; exit 1; }
  echo "  ok: exit $got"
}
echo "1) every item has a destination (issue, ADR, doc, accepted):"
check resolved 0
echo
echo "2) items with no destination, or one that is not a decision, are named:"
check unresolved 1
grep -q 'UNRESOLVED: The final make check' <(scripts/not-verified-check.sh "$fixtures/unresolved.md" || true)
echo
echo "3) a description with nothing unverified passes:"
check none 0
echo
echo "4) the same check reads PR_BODY, as CI passes it:"
PR_BODY="$(cat "$fixtures/unresolved.md")" scripts/not-verified-check.sh >/dev/null && { echo "  FAILED"; exit 1; }
echo "  ok: unresolved items fail from PR_BODY too"
echo
echo "5) CI runs it on pull requests, in shadow mode (reports, does not block):"
grep -n 'not-verified-check\|SHADOW' .github/workflows/evidence.yml | sed 's/^/  /'
grep -q 'not-verified-check' .github/workflows/evidence.yml
