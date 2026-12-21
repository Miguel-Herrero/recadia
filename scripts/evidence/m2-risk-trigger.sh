#!/usr/bin/env bash
# AC: risk classification runs on pull_request with a read-only token and hands the pull request number on as an artifact; a separate workflow_run workflow holds the label permission, checks out only the default branch, computes the label itself (never from the artifact) and validates the label and the pull request number; no workflow uses pull_request_target.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"
root="$PWD"
cls=.github/workflows/risk.yml
lab=.github/workflows/risk-label.yml
app=platform/risk/apply-label.sh
fail=0
ok() { echo "ok    $*"; }
bad() { echo "FAIL  $*"; fail=1; }
has() { grep -Eq -- "$2" "$1"; } # has <file> <regex>
code() { grep -Ev '^[[:space:]]*#' "$@"; } # a file without its comment lines

echo "1) no workflow uses pull_request_target (comments excluded):"
if code .github/workflows/*.yml | grep -q 'pull_request_target'; then
  bad "a workflow still mentions pull_request_target"
else
  ok "none"
fi

echo "2) the classifying workflow: pull_request, read-only, uploads an artifact, no write permission:"
has "$cls" '^  pull_request:' && ok "triggers on pull_request" || bad "$cls does not trigger on pull_request"
has "$cls" 'upload-artifact' && ok "uploads the result as an artifact" || bad "$cls does not upload an artifact"
if grep -Eq ': *write' "$cls"; then bad "$cls asks for a write permission"; else ok "no write permission"; fi
if grep -Eq 'gh pr edit|GH_TOKEN' "$cls"; then bad "$cls labels or uses a token"; else ok "does not label"; fi
if code "$cls" | grep -Eq '>risk-result/label|risk:(low|medium|high)'; then
  bad "$cls hands a label to the labeller"
else
  ok "the artifact carries no label"
fi

echo "3) the labelling workflow: workflow_run, label permission, only the default branch, never the PR's code:"
has "$lab" '^  workflow_run:' && ok "triggers on workflow_run" || bad "$lab does not trigger on workflow_run"
has "$lab" 'pull-requests: write' && ok "has the permission to label" || bad "$lab lacks pull-requests: write"
if code "$lab" | grep -Eq '^[[:space:]]+(ref|repository):|git (checkout|fetch|clone)|refs/pull'; then
  bad "$lab checks out something other than the default branch"
else
  ok "the only checkout is the default branch (no ref:, no repository:)"
fi
if code "$lab" | grep -Eq 'github\.event\.workflow_run\.(head_branch|display_title|pull_requests|head_repository)|github\.head_ref'; then
  bad "$lab uses an attacker-controlled field"
else
  ok "no attacker-controlled field is used"
fi
has "$lab" 'platform/risk/apply-label\.sh' && ok "the label is computed by apply-label.sh from the default branch" || bad "$lab does not call apply-label.sh"
if code "$lab" | grep -Eq 'dir/label|--add-label'; then bad "$lab takes a label from the artifact"; else ok "no label is read from the artifact"; fi

echo "4) apply-label.sh validates what it accepts:"
for tier in risk:low risk:medium risk:high; do
  has "$app" "$tier" && ok "accepts $tier" || bad "$app does not name $tier"
done
has "$app" 'risk:low \| risk:medium \| risk:high\) ;;' && ok "allow-list is exactly the three tiers" || bad "allow-list in $app differs"
has "$app" '\^\[1-9\]\[0-9\]' && ok "pull request number must be digits" || bad "$app does not check the number"
has "$app" 'headRefOid' && ok "number must belong to the run's head commit" || bad "$app does not tie the number to the run"
has "$app" 'FETCH_HEAD' && ok "the fetched head is checked against the run's commit" || bad "$app does not check the fetched head"

echo "5) behaviour, with a fake gh and a throwaway repository:"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
# "origin" is a repository that holds the pull request heads as refs/pull/<n>/head, as GitHub does.
g() { git -C "$tmp/origin" -c user.name=t -c user.email=t@example.invalid "$@"; }
git init -q "$tmp/origin"
mkdir -p "$tmp/origin/docs"
echo base >"$tmp/origin/docs/a.md"
g add -A && g commit -q -m base
base="$(g rev-parse HEAD)"
# PR 1: touches CI config, so the classifier says risk:high.
mkdir -p "$tmp/origin/.github/workflows"
echo x >"$tmp/origin/.github/workflows/x.yml"
g add -A && g commit -q -m ci
head1="$(g rev-parse HEAD)"
g update-ref refs/pull/1/head "$head1"
# PR 2: docs only, so risk:low.
g reset -q --hard "$base"
echo more >>"$tmp/origin/docs/a.md"
g add -A && g commit -q -m docs
head2="$(g rev-parse HEAD)"
g update-ref refs/pull/2/head "$head2"
g reset -q --hard "$base"
# "work" is the checkout of the default branch that the labeller runs in.
git clone -q "$tmp/origin" "$tmp/work"

mkdir "$tmp/bin"
cat >"$tmp/bin/gh" <<'EOF'
#!/usr/bin/env bash
# fake gh: answers `pr view`, records `pr edit` in $CALLS
case "$1 $2" in
  "pr view")
    n="$3"; field="$5"
    case "$n:$field" in
      1:headRefOid) echo "$HEAD1" ;; 1:baseRefOid) echo "$BASE" ;;
      2:headRefOid) echo "$HEAD2" ;; 2:baseRefOid) echo "$BASE" ;;
      *) exit 1 ;;
    esac ;;
  "pr edit") echo "$*" >>"$CALLS" ;;
  *) exit 1 ;;
esac
EOF
chmod +x "$tmp/bin/gh"
run() { # run <pr> <run-head>; output in $tmp/out, edits in $tmp/calls
  : >"$tmp/calls"
  (cd "$tmp/work" && PATH="$tmp/bin:$PATH" CALLS="$tmp/calls" BASE="$base" HEAD1="$head1" HEAD2="$head2" \
    "$root/$app" "$@") >"$tmp/out" 2>&1
}

# The artifact of a forged run can claim any label: apply-label.sh has no way to receive it, and
# the label comes from the classifier. PR 1 changes CI config; the artifact "says" risk:low.
printf '1\nrisk:low\n' >"$tmp/forged-artifact"
if run "$(head -1 "$tmp/forged-artifact")" "$head1" && grep -q -- '--add-label risk:high' "$tmp/calls" \
  && ! grep -q -- '--add-label risk:low' "$tmp/calls"; then
  ok "artifact claims risk:low for a CI change: ignored, risk:high applied"
else
  bad "a label from the artifact was believed"; cat "$tmp/out"
fi
if run 2 "$head2" && grep -q -- '--add-label risk:low' "$tmp/calls"; then
  ok "a docs-only pull request gets risk:low from the classifier"
else
  bad "docs-only pull request did not get risk:low"; cat "$tmp/out"
fi
if grep -q -- '--remove-label risk:high' "$tmp/calls" && grep -q -- '--remove-label risk:medium' "$tmp/calls"; then
  ok "the other tiers are removed"
else
  bad "other tiers not removed"
fi
if run 1 "$head2" && [[ ! -s "$tmp/calls" ]]; then
  ok "a number whose head is not the run's commit changes nothing"
else
  bad "a stale number was acted on"
fi
for evil in 0 abc '1;x' '' '-1' '01' '1 2'; do
  if run "$evil" "$head1" && false; then :; elif [[ ! -s "$tmp/calls" ]]; then
    ok "rejects number '$evil'"
  else
    bad "acted on number '$evil'"
  fi
done
if run 3 "$head1"; then bad "unknown pull request accepted"; else ok "an unknown pull request is refused"; fi

exit $fail
