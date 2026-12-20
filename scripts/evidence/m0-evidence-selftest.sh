#!/usr/bin/env bash
# AC: make evidence AC=<id> runs scripts/evidence/<id>.sh, stores the output
# under .evidence/ and fails on a non-zero exit; the PR runner runs what a
# description lists and fails when any of it fails. Uses the fixtures in
# scripts/evidence/testdata.
set -euo pipefail
export EVIDENCE_SCRIPTS="$PWD/scripts/evidence/testdata"
trap 'rm -f .evidence/selftest-*.txt' EXIT

check() { # check <description> <expected exit> <command...>
  local what="$1" want="$2" got=0
  shift 2
  "$@" >/dev/null 2>&1 || got=$?
  if [[ "$got" != "$want" ]]; then
    echo "  FAILED: $what: exit $got, want $want"
    exit 1
  fi
  echo "  ok: $what (exit $got)"
}

echo "1) make evidence:"
check "a passing script passes" 0 make --no-print-directory evidence AC=selftest-pass
grep -q '^checked: 2 + 2 = 4$' .evidence/selftest-pass.txt
grep -q '^PASS: selftest-pass$' .evidence/selftest-pass.txt
echo "  ok: its output is stored in .evidence/selftest-pass.txt, with PASS"
check "a failing script fails make" 2 make --no-print-directory evidence AC=selftest-fail
check "and the runner keeps the script's own exit code" 3 scripts/evidence/run.sh selftest-fail
grep -q '7 items' .evidence/selftest-fail.txt
grep -q '^FAIL: selftest-fail (exit 3)$' .evidence/selftest-fail.txt
echo "  ok: the failing output is stored too, with FAIL"
check "an unknown id fails" 2 scripts/evidence/run.sh selftest-missing
check "an id that is a path fails" 2 scripts/evidence/run.sh ../../etc/passwd

echo
echo "2) the PR runner (scripts/evidence/from-pr.sh):"
body='Evidence: `make evidence AC=selftest-pass` and again make evidence AC=selftest-pass.'
check "runs what the description lists" 0 env PR_BODY="$body" scripts/evidence/from-pr.sh
body=$'make evidence AC=selftest-pass\nmake evidence AC=selftest-fail'
check "fails when one listed evidence fails" 1 env PR_BODY="$body" scripts/evidence/from-pr.sh
check "fails when a listed id has no script" 1 env PR_BODY='make evidence AC=selftest-missing' scripts/evidence/from-pr.sh
check "skips evidence that only its own workflow can run" 0 env PR_BODY='make evidence AC=selftest-elsewhere' scripts/evidence/from-pr.sh
check "passes, saying so, when nothing is listed" 0 env PR_BODY='No runtime change.' scripts/evidence/from-pr.sh
summary=$(mktemp)
PR_BODY=$'make evidence AC=selftest-pass\nmake evidence AC=selftest-elsewhere' GITHUB_STEP_SUMMARY="$summary" \
  scripts/evidence/from-pr.sh >/dev/null
echo "  the job summary it writes:"
grep '^|' "$summary" | sed 's/^/    /'
rm -f "$summary"
