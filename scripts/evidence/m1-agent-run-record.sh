#!/usr/bin/env bash
# AC: each run leaves a record (model, harness, start and end, exit status,
# tokens or cost when the harness reports them) under .agent-runs/, posted on the PR.
source scripts/agent/testdata/sandbox.sh
run_agent 101
[[ "$status" -eq 0 ]] || { echo "$out"; exit 1; }
record="$(ls "$work"/.agent-runs/*-issue-101/record.json)"
echo "1) .agent-runs/$(basename "$(dirname "$record")")/record.json:"
jq . "$record" | sed 's/^/  /'
for field in run_id agent issue harness harness_version model_requested models_used base_sha branch \
  started_at ended_at runner_exit_status outcome pull_request cost_usd input_tokens output_tokens turns; do
  [[ "$(jq -r --arg f "$field" 'has($f) and (.[$f] != null)' "$record")" == true ]] || { echo "  FAILED: $field missing"; exit 1; }
done
echo "  ok: every field is there"
echo
echo "2) the same record, posted on the pull request:"
grep -q '| Models used | fake-model |' "$GH_STUB_DIR/pr-comment.md" || { echo "  FAILED: no record on the PR"; exit 1; }
sed 's/^/  | /' "$GH_STUB_DIR/pr-comment.md"
