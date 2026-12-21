#!/usr/bin/env bash
# AC: agents/auditor/evals/ holds cases from this repository's history that must be PASS, FAIL and NOT-EVIDENCE, whose own evidence behaves as that verdict needs; running the evals reports the auditor's score (here with a stand-in harness; the real one is make agent-evals).
source scripts/agent/testdata/sandbox.sh
fail() { echo "  FAILED: $*"; exit 1; }
cases="$repo/agents/auditor/evals"

echo "1) the cases, and what each must be:"
for c in "$cases"/*/; do
  printf '  %-24s %s: %s\n' "$(basename "$c")" "$(jq -r '.expect | join(", ")' "$c/case.json")" "$(jq -r .title "$c/case.json")"
done
for v in PASS FAIL NOT-EVIDENCE; do
  jq -se --arg v "$v" '[.[].expect[]] | index($v)' "$cases"/*/case.json >/dev/null || fail "no case expects $v"
done
for c in "$cases"/*/; do
  git -C "$repo" cat-file -e "$(jq -r .head "$c/case.json")^{commit}" || fail "$(basename "$c"): head is not in this repository's history"
done
echo "  ok: at least one of each, and every case starts from a commit of this repository"

echo
echo "2) each case's own evidence behaves as its verdict needs (run at that commit, no model):"
(cd "$repo" && scripts/agent/evals.sh --check) | sed 's/^/  /'

echo
echo "3) the evals report a score (fixture cases and a harness with no model: two answers right, one wrong):"
status=0
out="$(cd "$work" && EVALS_DIR="$repo/scripts/agent/testdata/evals" scripts/agent/evals.sh 2>&1)" || status=$?
sed 's/^/  /' <<<"$out"
grep -q 'auditor score: 2/3 criteria right (2/3 cases)' <<<"$out" || fail "the score line is wrong"
[[ "$status" -ne 0 ]] || fail "a miss did not fail the run"
grep -qE 'miss +criterion 1: expected NOT-EVIDENCE +got PASS +MISS' <<<"$out" || fail "the miss is not shown"
echo "  ok: the score is reported, the miss is named, and a miss makes the run fail"

echo
echo "4) with the real harness (not run here: it calls a model):"
dry="$(cd "$repo" && make --no-print-directory -n agent-evals RUNNER=probe)"
grep -qF 'scripts/agent/evals.sh' <<<"$dry" || fail "make agent-evals does not run the evals"
grep -q 'RUNNER="probe"' <<<"$dry" || fail "make agent-evals does not pass RUNNER on"
grep -q 'RUNNER:-claude-code' "$repo/scripts/agent/audit.sh" || fail "the default harness is not Claude Code"
echo "  ok: make agent-evals runs scripts/agent/evals.sh, whose audits default to the claude-code runner"
