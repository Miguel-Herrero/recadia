#!/usr/bin/env bash
# AC: the classifier gives the expected risk tier, and names the rule behind it, for one fixture
# diff per rule (high path classes, new dependency, size bump, lockfile-only bump, low paths),
# and the workflow labels pull requests on open and on every push, replacing the previous label.
set -euo pipefail
root="$(pwd)"
classify="$root/platform/risk/classify.sh"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
cd "$work"
git init -q .
git config user.email risk@example.invalid
git config user.name risk
git config commit.gpgsign false

put() { mkdir -p "$(dirname "$1")"; printf '%s\n' "${2:-content}" >"$1"; }
gen() { mkdir -p "$(dirname "$1")"; seq 1 "$2" >"$1"; } # a file of N lines
gomod() { # gomod <deps...>: the services/svc/go.mod requiring each "module version"
  { printf 'module example.invalid/svc\n\ngo 1.22\n\nrequire (\n'; for d in "$@"; do printf '\t%s\n' "$d"; done; printf ')\n'; } >services/svc/go.mod
}

# The base every case starts from.
mkdir -p services/svc
gomod "github.com/a/b v1.0.0"
put services/svc/go.sum "github.com/a/b v1.0.0 h1:aaa"
put services/svc/main.go "package main"
put docs/readme.md "old"
git add -A
git commit -q -m base
git tag base

fail=0
# case <name> <expected tier> <expected rule id> <setup function>
check() {
  local name="$1" want="$2" rule="$3" setup="$4" out
  git checkout -q -f base
  git clean -qfdx
  "$setup"
  git add -A
  git commit -q -m "$name"
  out="$("$classify" base HEAD)"
  local got; got="$(head -1 <<<"$out")"
  if [[ "$got" == "risk:$want" ]] && grep -q "^- \[$rule\]" <<<"$out"; then
    printf 'ok    %-26s %-12s rule %s\n' "$name" "$got" "$rule"
  else
    printf 'FAIL  %-26s got %s, want risk:%s with rule %s\n' "$name" "$got" "$want" "$rule"
    sed 's/^/      /' <<<"$out"
    fail=1
  fi
}

s_docs() { put docs/readme.md "new"; }
s_tests() { put services/svc/main_test.go "package main"; }
s_dashboard() { put platform/observability/grafana/dashboards/x.json "{}"; }
s_code() { put services/svc/main.go "package main // changed"; }
s_agents() { put agents/builder/instructions.md "x"; }
s_ci() { put .github/workflows/ci.yml "x"; }
s_migration() { put services/svc/migrations/002_add.sql "select 1;"; }
s_alerts() { put platform/alerts/rules/a.rules.yml "x"; }
s_risk() { put platform/risk/rules.tsv "x"; }
s_policy() { put gitops/policies/kyverno/require-limits.yaml "x"; }
s_ledger() { put services/svc/internal/ledger/entry.go "package ledger"; }
s_auth() { put services/svc/internal/auth/token.go "package auth"; }
s_api() { put services/svc/api/v1/orders.proto "syntax = \"proto3\";"; }
s_newdep() { gomod "github.com/a/b v1.0.0" "github.com/c/d v0.1.0"; }
s_bump() { gomod "github.com/a/b v1.0.1"; put services/svc/go.sum "github.com/a/b v1.0.1 h1:bbb"; }
s_bump_with_code() { s_bump; s_code; }
s_big_code() { gen services/svc/big.go 450; }
s_big_docs() { gen docs/big.md 450; }
s_big_high() { gen agents/big.md 450; }
s_big_excluded() { gen services/svc/testdata/fixture.json 450; put docs/readme.md "new"; }
s_big_lockfile() { gen services/svc/go.sum 450; s_code; }

check docs-only low low-risk-paths s_docs
check tests-only low low-risk-paths s_tests
check dashboards low low-risk-paths s_dashboard
check code-change medium default s_code
check agent-config high agent-config s_agents
check ci-workflow high ci-deploy-config s_ci
check migration high schema-migration s_migration
check alerts high alerts-slo s_alerts
check risk-rules high risk-rules s_risk
check kyverno-policy high ci-deploy-config s_policy
check ledger high money s_ledger
check auth high auth s_auth
check public-api high public-api s_api
check new-dependency high new-dependency s_newdep
check patch-bump low dependency-bump s_bump
check bump-plus-code medium default s_bump_with_code
check big-code-medium-to-high high size s_big_code
check big-docs-low-to-medium medium size s_big_docs
check big-high-stays-high high size s_big_high
check big-fixture-not-counted low low-risk-paths s_big_excluded
check big-lockfile-not-counted medium default s_big_lockfile

echo
echo "the workflow labels on open and on every push, replaces the previous label, and states shadow mode:"
wf="$root/.github/workflows/risk.yml"
lw="$root/.github/workflows/risk-label.yml"
check_has() { # check_has <file> <pattern>...
  local f="$1"; shift
  for pattern in "$@"; do
    grep -q "$pattern" "$f" || { echo "FAIL  $f does not contain: $pattern"; fail=1; continue; }
    echo "ok    $(basename "$f") has: $pattern"
  done
}
check_has "$wf" 'pull_request:' 'opened' 'synchronize' 'GITHUB_STEP_SUMMARY' 'SHADOW MODE'
check_has "$lw" 'workflow_run' 'apply-label.sh' 'SHADOW MODE'
check_has "$root/platform/risk/apply-label.sh" 'remove-label' 'add-label'
exit $fail
