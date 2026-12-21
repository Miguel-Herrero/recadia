#!/usr/bin/env bash
# AC: creating or changing a dashboard, an alert rule, a datasource or a silence through the observability MCP server is refused because of its service account's role (not only because the tool is not offered); the account is created by make up, is not an admin, no credential is committed, and the server is bound to 127.0.0.1.
set -euo pipefail
source scripts/lib/lite-prometheus.sh
make --no-print-directory up >/dev/null
set -a; source "${ENV_FILE:-.env.example}"; source platform/lite/.state/obs-mcp.env; set +a
grafana="http://127.0.0.1:${GRAFANA_PORT:-3000}"
client=scripts/lib/obs_mcp.py
shipped="http://127.0.0.1:${OBS_MCP_PORT:-8100}/mcp"
# Grafana as an administrator (the lite Grafana has no login), to look at what exists.
admin() { curl -sf --max-time 10 -u admin:admin "$@"; }
# With the service account's token, whatever the account may do: prints the HTTP status.
as_agent() { curl -s --max-time 10 -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $OBS_MCP_TOKEN" "$@"; }

name="recadia-obs-mcp-writer-$$"
cleanup() {
  docker rm -f "$name" >/dev/null 2>&1 || true
  admin -X DELETE "$grafana/api/dashboards/uid/obs-mcp-control" >/dev/null 2>&1 || true
}
trap cleanup EXIT

echo "1) the account was made by make up, is a Viewer and not an admin:"
admin "$grafana/api/serviceaccounts/search?query=obs-mcp-reader" | python3 -c '
import json, sys
accounts = [a for a in json.load(sys.stdin)["serviceAccounts"] if a["name"] == "obs-mcp-reader"]
assert len(accounts) == 1, f"expected one account obs-mcp-reader, found {len(accounts)}"
role = accounts[0]["role"]
assert role == "Viewer", f"role is {role}"
print("  obs-mcp-reader, role", role)'
[[ $(as_agent "$grafana/api/user") == 200 ]] || { echo "  its token is not accepted by Grafana"; exit 1; }
for path in /api/serviceaccounts/search /api/admin/settings /api/users /api/org/users; do
  code=$(as_agent "$grafana$path")
  [[ "$code" == 403 ]] || { echo "  GET $path with its token -> $code, expected 403"; exit 1; }
done
echo "  its token reads, and is refused (403) on service accounts, settings and users"

echo
echo "2) no credential is committed, and the token is kept out of git:"
if git grep -nIF -e "$OBS_MCP_TOKEN" -e 'glsa_' -- . ':!scripts/evidence/m2-obs-mcp-no-write.sh'; then
  echo "  a Grafana service account token is in a tracked file"; exit 1
fi
git check-ignore -q platform/lite/.state/obs-mcp.env || { echo "  platform/lite/.state/obs-mcp.env is not git-ignored"; exit 1; }
[[ $(stat -f '%Lp' platform/lite/.state/obs-mcp.env 2>/dev/null || stat -c '%a' platform/lite/.state/obs-mcp.env) == 600 ]] \
  || { echo "  the token file is not mode 600"; exit 1; }
echo "  no tracked file holds it; the token file is ignored and mode 600"

echo
echo "3) the server, and the log shipper, are published on 127.0.0.1 only:"
for svc in obs-mcp log-shipper; do
  ports=$(docker inspect "$(lite_compose ps -q $svc)" --format '{{range $p, $b := .NetworkSettings.Ports}}{{range $b}}{{.HostIp}} {{end}}{{end}}')
  for ip in $ports; do [[ "$ip" == 127.0.0.1 ]] || { echo "  $svc is published on $ip"; exit 1; }; done
done
lite_compose port obs-mcp 8000 | grep -qx "127.0.0.1:${OBS_MCP_PORT:-8100}"
echo "  obs-mcp 127.0.0.1:${OBS_MCP_PORT:-8100}; log-shipper publishes nothing"

echo
echo "4) the shipped server offers no write tool:"
tools=$("$client" "$shipped" tools)
for t in update_dashboard create_folder create_annotation; do
  ! grep -qx "$t" <<<"$tools" || { echo "  the shipped server offers $t"; exit 1; }
done
echo "  update_dashboard, create_folder and create_annotation are not offered"

echo
echo "5) the same token and a server that does offer write tools: Grafana refuses every write."
echo "   control: as an administrator, a dashboard can be created:"
admin -X POST "$grafana/api/dashboards/db" -H 'Content-Type: application/json' \
  -d '{"dashboard":{"uid":"obs-mcp-control","title":"obs-mcp control","panels":[],"schemaVersion":39},"overwrite":true}' >/dev/null
admin "$grafana/api/dashboards/uid/obs-mcp-control" >/dev/null
admin -X DELETE "$grafana/api/dashboards/uid/obs-mcp-control" >/dev/null
echo "  created and deleted"
lite_compose run -d --no-deps --name "$name" -p 127.0.0.1:18100:8000 obs-mcp \
  --transport streamable-http --address 0.0.0.0:8000 >/dev/null
writer=http://127.0.0.1:18100/mcp
for _ in $(seq 1 30); do "$client" "$writer" tools >/dev/null 2>&1 && break; sleep 2; done
tools=$("$client" "$writer" tools)
for t in update_dashboard alerting_manage_rules grafana_api_request; do
  grep -qx "$t" <<<"$tools" || { echo "  the control server does not offer $t"; exit 1; }
done
echo "  that server offers update_dashboard, alerting_manage_rules and grafana_api_request"

folder=$(admin "$grafana/api/folders" | python3 -c 'import json,sys; print(json.load(sys.stdin)[0]["uid"])')
silence_body='{"matchers":[{"name":"alertname","value":"ServiceDown","isRegex":false,"isEqual":true}],"startsAt":"2030-01-01T00:00:00Z","endsAt":"2030-01-02T00:00:00Z","createdBy":"obs-mcp-evidence","comment":"evidence"}'
datasource_body='{"name":"obs-mcp-evidence","type":"prometheus","url":"http://127.0.0.1:9","access":"proxy"}'
rule_args=$(python3 -c '
import json, sys
print(json.dumps({"operation": "create", "title": "obs-mcp-evidence", "rule_group": "obs-mcp-evidence", "folder_uid": sys.argv[1],
  "org_id": 1, "condition": "B", "for": "1m", "no_data_state": "OK", "exec_err_state": "OK",
  "data": [{"refId": "A", "datasourceUid": "prometheus", "model": {"expr": "vector(1)"}},
           {"refId": "B", "datasourceUid": "__expr__", "model": {"type": "threshold", "expression": "A", "conditions": [{"evaluator": {"type": "gt", "params": [0]}}]}}]}))' "$folder")
dashboard_args='{"dashboard":{"uid":"obs-mcp-evidence","title":"obs-mcp evidence","panels":[],"schemaVersion":39},"overwrite":true}'
datasource_args=$(python3 -c 'import json,sys; print(json.dumps({"method":"POST","endpoint":"/api/datasources","body":sys.argv[1]}))' "$datasource_body")
silence_args=$(python3 -c 'import json,sys; print(json.dumps({"method":"POST","endpoint":"/api/alertmanager/grafana/api/v2/silences","body":sys.argv[1]}))' "$silence_body")
datasource_change_args='{"method":"PUT","endpoint":"/api/datasources/uid/prometheus","body":"{\"name\":\"Prometheus\",\"type\":\"prometheus\",\"url\":\"http://127.0.0.1:9\",\"access\":\"proxy\"}"}'

refused() { # <what> <tool> <json args>: the call must fail, and Grafana must be the one saying no
  local out
  # A tool that proxies the API hands back Grafana's own status as its result; the others fail.
  if out=$("$client" "$writer" call "$2" "$3" 2>&1); then
    grep -q '"status":403' <<<"$out" || { echo "  $1: ACCEPTED: $out" | head -c 600; echo; return 1; }
  else
    grep -qiE '403|forbidden|permission|not authorized|access denied|unauthori' <<<"$out" \
      || { echo "  $1: failed, but not with a permission error: $out" | head -c 600; echo; return 1; }
  fi
  echo "  $1: refused: $(head -c 160 <<<"$out" | tr '\n' ' ')"
}
refused "create a dashboard   " update_dashboard "$dashboard_args"
refused "create an alert rule " alerting_manage_rules "$rule_args"
refused "create a datasource  " grafana_api_request "$datasource_args"
refused "change a datasource  " grafana_api_request "$datasource_change_args"
refused "create a silence     " grafana_api_request "$silence_args"

echo
echo "6) and nothing was created or changed:"
admin "$grafana/api/search?query=obs-mcp%20evidence" | python3 -c 'import json,sys; assert not json.load(sys.stdin), "a dashboard exists"'
admin "$grafana/api/datasources" | python3 -c '
import json, sys
ds = {d["name"]: d for d in json.load(sys.stdin)}
assert "obs-mcp-evidence" not in ds, "a datasource was created"
assert ds["Prometheus"]["url"] == "http://127.0.0.1:9090", "the Prometheus datasource was changed"'
admin "$grafana/api/prometheus/grafana/api/v1/rules" | python3 -c '
import json, sys
names = [r["name"] for g in json.load(sys.stdin)["data"]["groups"] for r in g["rules"]]
assert "obs-mcp-evidence" not in names, "an alert rule was created"'
admin "$grafana/api/alertmanager/grafana/api/v2/silences" | python3 -c '
import json, sys
assert not [s for s in json.load(sys.stdin) if s["createdBy"] == "obs-mcp-evidence"], "a silence was created"'
echo "  no dashboard, rule, datasource change or silence"
