#!/usr/bin/env bash
# AC: the triage repeat check uses the alert's name plus its job and city labels, so two services down at once get two incidents while a changing label (instance) does not open a second one; with several instances firing the run says which it investigates and TRIAGE_TARGET picks one; an incident whose marker has the name only still gets the comment and no duplicate.
# Uses a throwaway repository, a gh stub and a runner with no model.
source scripts/agent/testdata/sandbox.sh
fail() { echo "  FAILED: $*"; exit 1; }

export TRIAGE_ALERTS_FILE="$sandbox/alerts.json"
alerts() { # alerts <job:instance:startsAt>...: ServiceDown firing for each
  local a
  for a in "$@"; do IFS=: read -r j i t <<<"$a"; echo "$j $i $t"; done |
    jq -Rn '[inputs | split(" ") | {labels: {alertname: "ServiceDown", severity: "page", job: .[0], instance: .[1]},
      annotations: {summary: "down", description: "fake-mode: triage-found"},
      startsAt: .[2], status: {state: "active"}}]' >"$sandbox/alerts.json"
}
created() { grep -c '^gh issue create' "$GH_STUB_DIR/calls" || true; }
commented() { grep -c '^gh issue comment' "$GH_STUB_DIR/calls" || true; }
last_run() { ls -d "$work"/.agent-runs/*-triage-ServiceDown | sort | tail -1; }
marker_of() { grep -o '^<!-- triage-alert: [^>]*-->' "$GH_STUB_DIR/issue-create-body.md"; }

echo "1) two services down at once: one incident each, and the label that changes does not split one:"
alerts orders:pod-a:2026-12-22T10:00:00Z dispatch:pod-b:2026-12-22T10:05:00Z
TRIAGE_TARGET="job=orders" run_triage ServiceDown
[[ "$status" -eq 0 ]] || { echo "$out"; fail "orders: exit $status"; }
[[ "$(marker_of)" == '<!-- triage-alert: ServiceDown target=job=orders -->' ]] || fail "marker: $(marker_of)"
sleep 1
TRIAGE_TARGET="job=dispatch" run_triage ServiceDown
[[ "$status" -eq 0 ]] || { echo "$out"; fail "dispatch: exit $status"; }
[[ "$(created)" -eq 2 && "$(commented)" -eq 0 ]] || fail "$(created) issues, $(commented) comments; want 2 and 0"
[[ "$(marker_of)" == '<!-- triage-alert: ServiceDown target=job=dispatch -->' ]] || fail "marker: $(marker_of)"
echo "  ok: orders and dispatch down together opened two issues"
sleep 1
alerts orders:pod-z:2026-12-22T10:00:00Z dispatch:pod-b:2026-12-22T10:05:00Z
TRIAGE_TARGET="job=orders" run_triage ServiceDown
[[ "$status" -eq 0 ]] || { echo "$out"; fail "orders again: exit $status"; }
[[ "$(created)" -eq 2 && "$(commented)" -eq 1 ]] || fail "$(created) issues, $(commented) comments; want 2 and 1"
grep -q '^gh issue comment 900 ' "$GH_STUB_DIR/calls" || fail "orders did not comment on its own issue (900)"
echo "  ok: orders came back on another pod (instance changed): a comment on its own issue #900, no third issue"
sleep 1

echo
echo "2) with several targets firing the run says which it investigates, and a parameter picks another:"
TRIAGE_TARGET="" run_triage ServiceDown
[[ "$status" -eq 0 ]] || { echo "$out"; fail "exit $status"; }
grep -q '2 different targets of ServiceDown are firing (job=dispatch; job=orders): investigating job=orders;' <<<"$out" || fail "it did not say which: $out"
grep -q '^gh issue comment 900 ' "$GH_STUB_DIR/calls" || fail "not the longest firing (orders)"
grep -q 'job=orders' "$(last_run)/seen-prompt.md" && ! grep -q '"job": "dispatch"' "$(last_run)/seen-prompt.md" || fail "the agent was not given only the chosen target"
echo "  ok: said \"$(grep -o 'investigating [^;]*' <<<"$out")\"; the agent saw only that target"
sleep 1
TRIAGE_TARGET="job=dispatch" run_triage ServiceDown
[[ "$status" -eq 0 ]] || { echo "$out"; fail "exit $status"; }
grep -q '"job": "dispatch"' "$(last_run)/seen-prompt.md" && ! grep -q '"job": "orders"' "$(last_run)/seen-prompt.md" || fail "TARGET=job=dispatch did not pick dispatch"
grep -q '^gh issue comment 901 ' "$GH_STUB_DIR/calls" || fail "dispatch did not comment on #901"
echo "  ok: TARGET=job=dispatch investigated dispatch and commented on #901"
TRIAGE_TARGET="job=nothing" run_triage ServiceDown
[[ "$status" -eq 2 ]] || fail "an unmatched TARGET gave exit $status, want 2"
TRIAGE_TARGET="oops" run_triage ServiceDown
[[ "$status" -eq 2 ]] || fail "a malformed TARGET gave exit $status, want 2"
echo "  ok: a TARGET that matches nothing or is malformed exits 2"
sleep 1

echo
echo "3) an incident opened before this change (marker with the name only) still gets the comment, and no duplicate:"
jq -n '[{number: 77, url: "https://example.invalid/issues/77", body: "<!-- triage-alert: ServiceDown -->\nold"}]' >"$GH_STUB_DIR/open-issues.json"
n_created="$(created)" n_commented="$(commented)"
alerts payments:pod-q:2026-12-22T10:00:00Z
run_triage ServiceDown
[[ "$status" -eq 0 ]] || { echo "$out"; fail "exit $status"; }
[[ "$(created)" -eq "$n_created" && "$(commented)" -eq $((n_commented + 1)) ]] || fail "a duplicate was opened or no comment was made"
grep -q '^gh issue comment 77 ' "$GH_STUB_DIR/calls" || fail "it did not comment on the old issue #77"
echo "  ok: comment on #77; no new issue"
