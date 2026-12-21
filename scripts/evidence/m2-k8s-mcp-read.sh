#!/usr/bin/env bash
# AC: through the Kubernetes MCP server in the pull request environment, listing pods and events, reading a pod's logs and a Deployment's rollout status work; an ADR records the server and its pinned version and docs/playbook/agents.md says how a runner connects.
set -euo pipefail
cluster="${ENV_CLUSTER:-recadia-env}"
ns=recadia
port="${K8S_MCP_PORT_EVIDENCE:-18101}"
client=scripts/lib/obs_mcp.py   # a generic MCP client (streamable HTTP), despite its name
url="http://127.0.0.1:$port/mcp"
k() { kubectl --context "kind-$cluster" -n "$ns" "$@"; }
pf_pid=""
cleanup() {
  [[ -z "$pf_pid" ]] || kill "$pf_pid" 2>/dev/null || true
  make --no-print-directory env-down >/dev/null 2>&1 || true
}
trap cleanup EXIT
mcp_call() { "$client" "$url" call "$1" "$2"; }

echo "1) the docs: the ADR records the pinned server, docs/playbook/agents.md says how to connect:"
image=$(sed -n 's/^ *image: \(quay.io\/containers\/kubernetes_mcp_server:v[0-9.]*\)$/\1/p' platform/k8s/overlays/kind/k8s-mcp.yaml)
[[ -n "$image" ]] || { echo "  no pinned quay.io/containers/kubernetes_mcp_server:vX.Y.Z image in platform/k8s/overlays/kind/k8s-mcp.yaml"; exit 1; }
adr=$(ls docs/adr/*-kubernetes-mcp*.md)
grep -q "$image" "$adr" || { echo "  $adr does not name $image"; exit 1; }
grep -q "$(basename "$adr")" docs/adr/README.md || { echo "  the ADR is not in docs/adr/README.md"; exit 1; }
grep -q "$(basename "$adr")" mkdocs.yml || { echo "  the ADR is not in mkdocs.yml"; exit 1; }
grep -q 'make env-mcp' docs/playbook/agents.md || { echo "  docs/playbook/agents.md does not say how to connect (make env-mcp)"; exit 1; }
grep -q 'http://127.0.0.1:8101/mcp' docs/playbook/agents.md || { echo "  docs/playbook/agents.md does not give the server's address"; exit 1; }
echo "  $(basename "$adr") records $image; docs/playbook/agents.md gives make env-mcp and the address"

echo
echo "2) the environment is up, with the MCP server ready:"
make --no-print-directory env-up >/dev/null
k rollout status deployment/k8s-mcp --timeout=120s
[[ $(k get deployment k8s-mcp -o jsonpath='{.spec.template.spec.serviceAccountName}') == k8s-mcp ]]
echo "  k8s-mcp runs as the ServiceAccount k8s-mcp"

echo
echo "3) a runner connects the way the docs say (a port-forward to the loopback) and sees the read tools:"
kubectl --context "kind-$cluster" -n "$ns" port-forward --address 127.0.0.1 svc/k8s-mcp "$port:8080" >/dev/null 2>&1 &
pf_pid=$!
for _ in $(seq 1 30); do "$client" "$url" tools >/dev/null 2>&1 && break; sleep 1; done
tools=$("$client" "$url" tools)
for t in pods_list_in_namespace pods_get pods_log events_list resources_get resources_list; do
  grep -qx "$t" <<<"$tools" || { echo "  tool $t is not offered; the server offers:"; sed 's/^/    /' <<<"$tools"; exit 1; }
done
echo "  pods_list_in_namespace pods_get pods_log events_list resources_get resources_list"

echo
echo "4) pods can be listed:"
pods=$(mcp_call pods_list_in_namespace "{\"namespace\":\"$ns\"}")
for s in orders dispatch courier-location city-sim city-view mysql nats k8s-mcp; do
  grep -q "$s" <<<"$pods" || { echo "  no pod of $s in the list:"; head -c 800 <<<"$pods"; exit 1; }
done
echo "  orders, dispatch, courier-location, city-sim, city-view, mysql, nats and k8s-mcp are in the list"

echo
echo "5) events can be listed (the rollout of this environment left some):"
events=$(mcp_call events_list "{\"namespace\":\"$ns\"}")
grep -qE 'Scheduled|Pulled|Started' <<<"$events" || { echo "  no Scheduled, Pulled or Started event:"; head -c 800 <<<"$events"; exit 1; }
head -c 400 <<<"$events"; echo

echo
echo "6) a pod's logs can be read (the orders pod, which the evidence makes print something):"
pod=$(k get pods -l app.kubernetes.io/name=orders -o jsonpath='{.items[0].metadata.name}')
logs=""
for _ in $(seq 1 20); do
  logs=$(mcp_call pods_log "{\"namespace\":\"$ns\",\"name\":\"$pod\"}") && [[ -n "${logs//[[:space:]]/}" ]] && break
  sleep 2
done
[[ -n "${logs//[[:space:]]/}" ]] || { echo "  no log line from $pod"; exit 1; }
grep -qiE 'orders|listen|start|level' <<<"$logs" || { echo "  the log of $pod does not look like its own:"; head -c 400 <<<"$logs"; exit 1; }
head -c 300 <<<"$logs"; echo

echo
echo "7) a Deployment's rollout status can be read:"
dep=$(mcp_call resources_get "{\"apiVersion\":\"apps/v1\",\"kind\":\"Deployment\",\"namespace\":\"$ns\",\"name\":\"orders\"}")
grep -q 'availableReplicas' <<<"$dep" || { echo "  no availableReplicas in the Deployment's status:"; head -c 600 <<<"$dep"; exit 1; }
grep -E 'availableReplicas|readyReplicas|updatedReplicas|observedGeneration' <<<"$dep" | sed 's/^/  /'
