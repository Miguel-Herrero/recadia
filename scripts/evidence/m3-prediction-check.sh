#!/usr/bin/env bash
# AC: make prediction-check PR=<n> evaluates each prediction of a merged pull request against Prometheus and Loki and posts one comment saying, per line, held, broken, or could not be checked and why; a query with no data is never held, and a false prediction is broken.
set -euo pipefail
work="$(mktemp -d)"
server_pid=""
trap '[[ -z "$server_pid" ]] || kill "$server_pid" 2>/dev/null || true; rm -rf "$work"' EXIT
port="${PREDICTION_FIXTURE_PORT:-19477}"

# Fixture: a pull request merged at 2026-01-01T00:00:00Z (unix 1767225600) and a Grafana that
# answers with known numbers. Nothing here touches a real pull request or a real cluster.
t0=1767225600
cat >"$work/fixture.json" <<EOF
{
  "sum(held_bound)":   {"default": 2},
  "sum(broken_bound)": {"default": 9},
  "sum(unassigned)":   {"at": {"$t0": 10, "$((t0 + 7200))": 4}},
  "sum(flat_up)":      {"default": 3},
  "sum(steady)":       {"at": {"$t0": 100, "$((t0 + 3600))": 103}},
  "sum(two_series)":   {"default": 1, "series": 2},
  "sum(future)":       {"default": 1},
  "sum(count_over_time({service_name=\"orders\"} |= \"error\" | json [1h]))": {"default": 0}
}
EOF
python3 -I scripts/lib/fake_grafana.py "$port" "$work/fixture.json" &
server_pid=$!
for _ in $(seq 1 30); do curl -s "http://127.0.0.1:$port/" >/dev/null 2>&1 && break; sleep 0.2; done

cat >"$work/body.md" <<'EOF'
## What and why
fixture

## Post-deploy prediction

Orders are assigned faster.

```prediction
promql: sum(held_bound) | < 5 | 15m
promql: sum(broken_bound) | < 5 | 15m
promql: sum(no_such_metric) | < 5 | 15m
promql: sum(unassigned) | down | 2h
promql: sum(flat_up) | up | 15m
promql: sum(steady) | unchanged 5% | 1h
promql: sum(two_series) | < 5 | 15m
promql: sum(future) | < 5 | 60d
logql: sum(count_over_time({service_name="orders"} |= "error" | json [$WINDOW])) | <= 0 | 1h
promql: sum(held_bound) | soon | 15m
```
EOF
python3 -I - "$work" <<'EOF'
import json, sys
w = sys.argv[1]
body = open(f"{w}/body.md").read()
json.dump({"body": body, "mergedAt": "2026-01-01T00:00:00Z", "state": "MERGED"}, open(f"{w}/pr.json", "w"))
json.dump({"body": "## Post-deploy prediction\n\nsum(held_bound) < 5", "mergedAt": None, "state": "OPEN"}, open(f"{w}/open.json", "w"))
EOF

# A gh that serves the fixture pull request and records every comment instead of posting it.
cat >"$work/gh" <<'EOF'
#!/usr/bin/env bash
case "$1 $2" in
  "pr view") cat "${FAKE_PR_FILE:-$FAKE_PR}" ;;
  "pr comment") printf '%s\n' "$*" >>"$FAKE_CALLS"; printf '%s' "$5" >"$FAKE_COMMENT" ;;
  *) echo "unexpected gh call: $*" >&2; exit 1 ;;
esac
EOF
chmod +x "$work/gh"
export GH="$work/gh" FAKE_PR="$work/pr.json" FAKE_CALLS="$work/calls" FAKE_COMMENT="$work/comment.md"
export GRAFANA_URL="http://127.0.0.1:$port" PREDICTION_NOW=2026-02-01T00:00:00Z

echo "1) make prediction-check PR=7 posts exactly one comment:"
make --no-print-directory prediction-check PR=7 >"$work/out.txt"
[[ $(grep -c '^pr comment ' "$work/calls") -eq 1 ]] || { echo "  expected one gh pr comment call"; cat "$work/calls"; exit 1; }
grep -q '^pr comment 7 --body' "$work/calls" || { echo "  the comment is not on PR 7"; exit 1; }
sed 's/^/  /' "$work/comment.md"

echo
echo "2) each line has the verdict the fixture implies:"
verdict() { # verdict <prediction fragment> <expected verdict>
  local line
  line=$(grep -F -- "$1" "$work/comment.md" | head -n1)
  [[ -n "$line" ]] || { echo "  no row for: $1"; exit 1; }
  grep -qF "**$2**" <<<"$line" || { echo "  '$1' should be $2, got: $line"; exit 1; }
  echo "  $2: $1"
}
verdict 'sum(held_bound) \| < 5' held
verdict 'sum(broken_bound)' broken
verdict 'sum(no_such_metric)' 'could not be checked'
verdict 'sum(unassigned)' held
verdict 'sum(flat_up)' broken
verdict 'sum(steady)' held
verdict 'sum(two_series)' 'could not be checked'
verdict 'sum(future)' 'could not be checked'
verdict 'logql: sum(count_over_time' held
verdict '\| soon \|' 'could not be checked'
verdict 'Orders are assigned faster.' 'could not be checked'
grep -q 'returned no data' "$work/comment.md" || { echo "  the no-data reason is missing"; exit 1; }
[[ $(grep -c '\*\*held\*\*' "$work/comment.md") -eq 4 ]] || { echo "  expected exactly four held"; exit 1; }

echo
echo "3) a pull request that is not merged is refused, and nothing is posted:"
rm -f "$work/calls"
if FAKE_PR_FILE="$work/open.json" python3 -I scripts/prediction_check.py 8 2>"$work/err.txt"; then echo "  an open PR was checked"; exit 1; fi
sed 's/^/  /' "$work/err.txt"
[[ ! -e "$work/calls" ]] || { echo "  a comment was posted"; exit 1; }

echo
echo "4) an unreachable Grafana gives could not be checked, never held:"
GRAFANA_URL="http://127.0.0.1:1" PREDICTION_DRY_RUN=1 python3 -I scripts/prediction_check.py 7 >"$work/down.md"
! grep -q '\*\*held\*\*' "$work/down.md" || { echo "  held without data"; exit 1; }
grep -q 'unreachable' "$work/down.md" || { echo "  the reason is missing"; exit 1; }
echo "  no verdict is held; the reason says unreachable"
