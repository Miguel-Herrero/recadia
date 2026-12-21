#!/usr/bin/env bash
# Idempotent: creates the read-only Grafana service account of the observability MCP server and a
# token for it, and keeps the token in platform/lite/.state/obs-mcp.env (git-ignored, mode 600) for
# `make up` to hand to the server. The account is a Viewer, never an admin (ADR 0018).
#
# Grafana here has no login and treats an anonymous caller as an admin, so setting this up needs no
# secret; that is the only reason it can run unattended. After `make reset` the old token is gone
# with the rest of Grafana's data, and a new one is made.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
state="$here/.state/obs-mcp.env"
grafana="http://127.0.0.1:${GRAFANA_PORT:-3000}"
name="obs-mcp-reader"

api() { curl -sf --max-time 10 -H 'Content-Type: application/json' "$@"; }
json() { python3 -c 'import json,sys; d=json.load(sys.stdin)
for k in sys.argv[1].split("."):
    d=d[int(k)] if k.isdigit() else d[k]
print(d)' "$1"; }

# The account, if it exists: "<id> <role>".
account=$(api "$grafana/api/serviceaccounts/search?query=$name" | python3 -c '
import json, sys
for a in json.load(sys.stdin)["serviceAccounts"]:
    if a["name"] == sys.argv[1]:
        print(a["id"], a["role"]); break' "$name")
id="${account%% *}"

# A token we already made is kept while Grafana still accepts it and the account is still a Viewer.
if [[ -n "$id" && "${account##* }" == Viewer && -f "$state" ]]; then
  old=$(sed -n 's/^OBS_MCP_TOKEN=//p' "$state")
  if [[ -n "$old" ]] && api -H "Authorization: Bearer $old" "$grafana/api/user" >/dev/null 2>&1; then
    echo "obs-mcp: service account $name and its token are in place"
    exit 0
  fi
fi

if [[ -z "$id" ]]; then
  id=$(api -X POST "$grafana/api/serviceaccounts" -d "{\"name\":\"$name\",\"role\":\"Viewer\"}" | json id)
else
  # Whatever role it was left with, it goes back to Viewer.
  api -X PATCH "$grafana/api/serviceaccounts/$id" -d '{"role":"Viewer"}' >/dev/null
fi
for t in $(api "$grafana/api/serviceaccounts/$id/tokens" | python3 -c 'import json,sys; print(*[t["id"] for t in json.load(sys.stdin)])'); do
  api -X DELETE "$grafana/api/serviceaccounts/$id/tokens/$t" >/dev/null
done
token=$(api -X POST "$grafana/api/serviceaccounts/$id/tokens" -d "{\"name\":\"lite-$(date +%s)\"}" | json key)

mkdir -p "$(dirname "$state")"
umask 077
printf 'OBS_MCP_TOKEN=%s\n' "$token" >"$state"
echo "obs-mcp: service account $name (Viewer) and a new token created"
