#!/usr/bin/env bash
# AC: the playbook and the pull request template describe the checkable form of a prediction (query, expectation, window), the parser reads that form, and a prediction left in free text is reported as not checked, never as held.
set -euo pipefail
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
check=scripts/prediction_check.py

echo "1) the playbook and the template describe the form:"
for f in docs/playbook/evidence.md .github/pull_request_template.md; do
  for word in promql logql '<expectation>' '<window>' unchanged; do
    grep -qF -- "$word" "$f" || { echo "  $f does not mention '$word'"; exit 1; }
  done
  echo "  $f describes it"
done

echo
echo "2) the parser reads a well-formed prediction, with pipes inside a LogQL query:"
cat >"$work/ok.md" <<'EOF'
## What and why
x

## Post-deploy prediction

```prediction
promql: histogram_quantile(0.95, sum by (le) (rate(http_server_duration_bucket[$WINDOW]))) | < 0.4 | 15m
logql: sum(count_over_time({service_name="orders"} |= "error" | json [$WINDOW])) | unchanged 5% | 1h
promql: sum(orders_unassigned) | down | 2h
```

## Risk
low
EOF
out=$(python3 -I "$check" --parse "$work/ok.md")
echo "$out" | sed 's/^/  /'
[[ $(grep -c '^promql\|^logql' <<<"$out") -eq 3 ]] || { echo "  expected three predictions"; exit 1; }
grep -qF '|= "error" | json [1h]' <<<"$out" || { echo "  the pipes of the LogQL query were lost, or \$WINDOW was not replaced"; exit 1; }

echo
echo "3) free text and malformed lines are not predictions:"
cat >"$work/free.md" <<'EOF'
## Post-deploy prediction

Orders are assigned faster and nothing else moves.

```prediction
promql: up | soon | 15m
promql: up | < 1
sum(up) | < 1 | 15m
```
EOF
out=$(python3 -I "$check" --parse "$work/free.md")
echo "$out" | sed 's/^/  /'
[[ $(grep -c '^error:' <<<"$out") -eq 3 ]] || { echo "  expected three malformed lines"; exit 1; }
grep -q '^free-text: Orders are assigned' <<<"$out" || { echo "  free text was not reported"; exit 1; }

echo
echo "4) a PR whose only prediction is free text gets 'could not be checked', and no 'held':"
cat >"$work/pr.json" <<'EOF'
{"body": "## Post-deploy prediction\n\nOrders are assigned faster.\n", "mergedAt": "2026-01-01T00:00:00Z", "state": "MERGED"}
EOF
cat >"$work/gh" <<'EOF'
#!/usr/bin/env bash
[[ "$1 $2" == "pr view" ]] && cat "$FAKE_PR"
EOF
chmod +x "$work/gh"
out=$(GH="$work/gh" FAKE_PR="$work/pr.json" PREDICTION_DRY_RUN=1 PREDICTION_NOW=2026-02-01T00:00:00Z python3 -I "$check" 1)
echo "$out" | sed 's/^/  /'
grep -q '\*\*could not be checked\*\*' <<<"$out" || { echo "  free text was not reported as not checked"; exit 1; }
! grep -q '\*\*held\*\*' <<<"$out" || { echo "  free text was reported as held"; exit 1; }
echo "  free text: could not be checked"
