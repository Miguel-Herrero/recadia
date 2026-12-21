#!/usr/bin/env bash
# AC: make prediction-check reads the real Grafana, Prometheus and Loki of the lite profile: a prediction that holds is held, one that is false is broken, and a query with no data (metrics or logs) is could not be checked.
# The stub in m3-prediction-check proves the logic; this proves the proxy paths and the response
# shape against the real services. gh is faked, so no real pull request is touched.
set -euo pipefail
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
source scripts/lib/lite-prometheus.sh
set -a; source "${ENV_FILE:-.env.example}"; set +a

echo "1) make up starts the lite profile and orders reports to Prometheus:"
make --no-print-directory up
for _ in $(seq 1 24); do
  [[ $(prom_query 'target_info{job="orders"}') -ge 1 ]] && ok=1 && break; ok=0; sleep 5
done
[[ $ok -eq 1 ]] || { echo "  no target_info for job orders"; exit 1; }
echo "  target_info{job=\"orders\"} present"

# Pretend the change reached the stack now, and let a one-minute window pass so that the check
# reads samples that exist (queries are evaluated at the end of the window).
deployed=$(date -u +%Y-%m-%dT%H:%M:%SZ)
echo
echo "2) wait for a one-minute window after the pretend deploy ($deployed):"
sleep 65

# Grafana is reached through the datasource proxy, as the playbook says.
export GRAFANA_URL="http://127.0.0.1:${GRAFANA_PORT:-3000}"
for _ in $(seq 1 12); do curl -sf "$GRAFANA_URL/api/health" >/dev/null && break; sleep 5; done

python3 -I - "$work" "$deployed" <<'EOF'
import json, sys
w, deployed = sys.argv[1:3]
body = """## What and why
live fixture

## Post-deploy prediction

```prediction
promql: count(target_info{job="orders"}) | >= 1 | 1m
promql: count(target_info{job="orders"}) | < 1 | 1m
promql: sum(recadia_no_such_metric) | < 5 | 1m
logql: sum(count_over_time({service_name="orders"}[10m])) | > 0 | 1m
logql: sum(count_over_time({service_name="recadia-no-such-service"}[10m])) | >= 0 | 1m
```
"""
json.dump({"body": body, "mergedAt": deployed, "state": "MERGED"}, open(f"{w}/pr.json", "w"))
EOF

cat >"$work/gh" <<'EOF'
#!/usr/bin/env bash
case "$1 $2" in
  "pr view") cat "$FAKE_PR" ;;
  "pr comment") printf '%s\n' "$*" >>"$FAKE_CALLS"; printf '%s' "$5" >"$FAKE_COMMENT" ;;
  *) echo "unexpected gh call: $*" >&2; exit 1 ;;
esac
EOF
chmod +x "$work/gh"
export GH="$work/gh" FAKE_PR="$work/pr.json" FAKE_CALLS="$work/calls" FAKE_COMMENT="$work/comment.md"

echo
echo "3) make prediction-check against the real Grafana posts one comment:"
make --no-print-directory prediction-check PR=7 >"$work/out.txt"
[[ $(grep -c '^pr comment ' "$work/calls") -eq 1 ]] || { echo "  expected one gh pr comment call"; cat "$work/calls"; exit 1; }
sed 's/^/  /' "$work/comment.md"

echo
echo "4) each line has the verdict the real stack implies:"
verdict() { # verdict <prediction fragment> <expected verdict>
  local line
  line=$(grep -F -- "$1" "$work/comment.md" | head -n1)
  [[ -n "$line" ]] || { echo "  no row for: $1"; exit 1; }
  grep -qF "**$2**" <<<"$line" || { echo "  '$1' should be $2, got: $line"; exit 1; }
  echo "  $2: $1"
}
verdict '>= 1 \| 1m' held
verdict '< 1 \| 1m' broken
verdict 'recadia_no_such_metric' 'could not be checked'
verdict 'logql: sum(count_over_time({service_name="orders"}' held
verdict 'recadia-no-such-service' 'could not be checked'
[[ $(grep -c 'returned no data' "$work/comment.md") -eq 2 ]] || { echo "  expected the no-data reason on two lines"; exit 1; }
echo "  the two no-data queries say the query returned no data"
