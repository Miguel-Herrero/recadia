#!/usr/bin/env bash
# AC: exec, delete, scale, patch and reading a Secret are refused by Kubernetes RBAC for the Kubernetes MCP server's ServiceAccount, not only by the server's read-only switches: a second server that does offer write tools, with the same account, is refused by the API server, and nothing changes.
set -euo pipefail
cluster="${ENV_CLUSTER:-recadia-env}"
ns=recadia
sa="system:serviceaccount:$ns:k8s-mcp"
port="${K8S_MCP_PORT_EVIDENCE:-18102}"
client=scripts/lib/obs_mcp.py   # a generic MCP client (streamable HTTP), despite its name
shipped="http://127.0.0.1:$port/mcp"
writer_port=$((port + 1))
writer="http://127.0.0.1:$writer_port/mcp"
k() { kubectl --context "kind-$cluster" -n "$ns" "$@"; }
pids=()
cleanup() {
  for p in "${pids[@]:-}"; do [[ -z "$p" ]] || kill "$p" 2>/dev/null || true; done
  make --no-print-directory env-down >/dev/null 2>&1 || true
}
trap cleanup EXIT

echo "1) the environment is up, and the account is bound by a namespaced Role, not a ClusterRole:"
make --no-print-directory env-up >/dev/null
k rollout status deployment/k8s-mcp --timeout=120s >/dev/null
bindings=$(kubectl --context "kind-$cluster" get rolebindings,clusterrolebindings -A -o json | python3 -c '
import json, sys
out = []
for b in json.load(sys.stdin)["items"]:
    for s in b.get("subjects") or []:
        if s.get("kind") == "ServiceAccount" and s.get("name") == "k8s-mcp":
            meta, ref = b["metadata"], b["roleRef"]
            out.append("%s %s/%s -> %s %s" % (b["kind"], meta.get("namespace", "-"), meta["name"], ref["kind"], ref["name"]))
print("\n".join(out))')
echo "$bindings" | sed 's/^/  /'
[[ "$bindings" == "RoleBinding recadia/k8s-mcp-viewer -> Role k8s-mcp-viewer" ]] \
  || { echo "  expected exactly one binding, a RoleBinding to the Role k8s-mcp-viewer"; exit 1; }

echo
echo "2) the Role has read verbs only, and no Secret, ConfigMap or pods/exec:"
k get role k8s-mcp-viewer -o json | python3 -c '
import json, sys
rules = json.load(sys.stdin)["rules"]
allowed = {"get", "list", "watch"}
for r in rules:
    assert set(r["verbs"]) <= allowed, f"write verb in {r}"
    for res in r["resources"]:
        assert res not in ("secrets", "configmaps", "pods/exec", "pods/attach", "pods/portforward", "*"), f"{res} in {r}"
        assert not res.endswith("/scale"), f"{res} in {r}"
print("  verbs:", sorted({v for r in rules for v in r["verbs"]}))'

echo
echo "3) Kubernetes answers the account itself (kubectl auth can-i, as the account):"
can() { kubectl --context "kind-$cluster" auth can-i "$@" --as="$sa" 2>/dev/null || true; }
for q in "list pods -n $ns" "get pods --subresource=log -n $ns" "list events -n $ns" "get deployments.apps -n $ns"; do
  [[ $(can $q) == yes ]] || { echo "  can-i $q: no, expected yes"; exit 1; }
  echo "  can-i $q: yes"
done
for q in "create pods --subresource=exec -n $ns" "delete pods -n $ns" "delete deployments.apps -n $ns" \
  "update deployments.apps --subresource=scale -n $ns" "patch deployments.apps -n $ns" "patch pods -n $ns" \
  "create deployments.apps -n $ns" "get secrets -n $ns" "list secrets -n $ns" "list configmaps -n $ns" \
  "list pods -n kube-system" "list pods --all-namespaces" "list secrets -n kube-system"; do
  [[ $(can $q) == no ]] || { echo "  can-i $q: yes, expected no"; exit 1; }
  echo "  can-i $q: no"
done

echo
echo "4) the shipped server offers no write tool:"
kubectl --context "kind-$cluster" -n "$ns" port-forward --address 127.0.0.1 svc/k8s-mcp "$port:8080" >/dev/null 2>&1 &
pids+=($!)
for _ in $(seq 1 30); do "$client" "$shipped" tools >/dev/null 2>&1 && break; sleep 1; done
tools=$("$client" "$shipped" tools)
for t in pods_exec pods_delete pods_run resources_delete resources_create_or_update; do
  ! grep -qx "$t" <<<"$tools" || { echo "  the shipped server offers $t"; exit 1; }
done
echo "  pods_exec, pods_delete, pods_run, resources_delete and resources_create_or_update are not offered"

echo
echo "5) the same account behind a server that does offer write tools: the API server refuses every write."
image=$(k get deployment k8s-mcp -o jsonpath='{.spec.template.spec.containers[0].image}')
k apply -f - >/dev/null <<EOF
apiVersion: v1
kind: ConfigMap
metadata: {name: k8s-mcp-control}
data:
  config.toml: |
    port = "8080"
    stateless = true
    toolsets = ["core"]
---
apiVersion: apps/v1
kind: Deployment
metadata: {name: k8s-mcp-control}
spec:
  replicas: 1
  selector: {matchLabels: {app.kubernetes.io/name: k8s-mcp-control}}
  template:
    metadata: {labels: {app.kubernetes.io/name: k8s-mcp-control}}
    spec:
      serviceAccountName: k8s-mcp
      containers:
        - name: k8s-mcp
          image: $image
          imagePullPolicy: IfNotPresent
          ports: [{name: http, containerPort: 8080}]
          volumeMounts: [{name: config, mountPath: /etc/kubernetes-mcp-server, readOnly: true}]
      volumes: [{name: config, configMap: {name: k8s-mcp-control}}]
EOF
k rollout status deployment/k8s-mcp-control --timeout=120s >/dev/null
kubectl --context "kind-$cluster" -n "$ns" port-forward --address 127.0.0.1 deploy/k8s-mcp-control "$writer_port:8080" >/dev/null 2>&1 &
pids+=($!)
for _ in $(seq 1 30); do "$client" "$writer" tools >/dev/null 2>&1 && break; sleep 1; done
tools=$("$client" "$writer" tools)
for t in pods_exec pods_delete resources_delete resources_create_or_update; do
  grep -qx "$t" <<<"$tools" || { echo "  the control server does not offer $t; it offers:"; sed 's/^/    /' <<<"$tools"; exit 1; }
done
echo "  that server offers pods_exec, pods_delete, resources_delete and resources_create_or_update"

orders_pod=$(k get pods -l app.kubernetes.io/name=orders -o jsonpath='{.items[0].metadata.name}')
generation_before=$(k get deployment orders -o jsonpath='{.metadata.generation}')
replicas_before=$(k get deployment orders -o jsonpath='{.spec.replicas}')

refused() { # <what> <tool> <json args>: the call must not succeed, and Kubernetes must be the one saying no
  local out
  if out=$("$client" "$writer" call "$2" "$3" 2>&1); then
    echo "  $1: ACCEPTED: $(head -c 400 <<<"$out")"; return 1
  fi
  grep -qiE 'forbidden|cannot (create|delete|update|patch|get|list)|is not allowed' <<<"$out" \
    || { echo "  $1: failed, but not with a Kubernetes permission error: $(head -c 400 <<<"$out")"; return 1; }
  echo "  $1: refused: $(head -c 150 <<<"$out" | tr '\n' ' ')"
}
refused "exec in a pod            " pods_exec "{\"namespace\":\"$ns\",\"name\":\"$orders_pod\",\"command\":[\"true\"]}"
refused "delete a pod             " pods_delete "{\"namespace\":\"$ns\",\"name\":\"$orders_pod\"}"
refused "delete a Deployment      " resources_delete "{\"apiVersion\":\"apps/v1\",\"kind\":\"Deployment\",\"namespace\":\"$ns\",\"name\":\"orders\"}"
refused "scale a Deployment       " resources_create_or_update "{\"resource\":\"{\\\"apiVersion\\\":\\\"apps/v1\\\",\\\"kind\\\":\\\"Deployment\\\",\\\"metadata\\\":{\\\"name\\\":\\\"orders\\\",\\\"namespace\\\":\\\"$ns\\\"},\\\"spec\\\":{\\\"replicas\\\":0}}\"}"
refused "patch a Deployment       " resources_create_or_update "{\"resource\":\"{\\\"apiVersion\\\":\\\"apps/v1\\\",\\\"kind\\\":\\\"Deployment\\\",\\\"metadata\\\":{\\\"name\\\":\\\"orders\\\",\\\"namespace\\\":\\\"$ns\\\",\\\"labels\\\":{\\\"patched\\\":\\\"yes\\\"}}}\"}"
refused "create a ConfigMap       " resources_create_or_update "{\"resource\":\"{\\\"apiVersion\\\":\\\"v1\\\",\\\"kind\\\":\\\"ConfigMap\\\",\\\"metadata\\\":{\\\"name\\\":\\\"evidence\\\",\\\"namespace\\\":\\\"$ns\\\"}}\"}"
refused "read the MySQL Secret    " resources_get "{\"apiVersion\":\"v1\",\"kind\":\"Secret\",\"namespace\":\"$ns\",\"name\":\"mysql\"}"
refused "list Secrets             " resources_list "{\"apiVersion\":\"v1\",\"kind\":\"Secret\",\"namespace\":\"$ns\"}"
refused "list pods in kube-system " pods_list_in_namespace "{\"namespace\":\"kube-system\"}"

echo
echo "6) and nothing changed:"
[[ $(k get pod "$orders_pod" -o jsonpath='{.metadata.name}') == "$orders_pod" ]] || { echo "  the orders pod is gone"; exit 1; }
[[ $(k get deployment orders -o jsonpath='{.metadata.generation}') == "$generation_before" ]] || { echo "  the orders Deployment was changed"; exit 1; }
[[ $(k get deployment orders -o jsonpath='{.spec.replicas}') == "$replicas_before" ]] || { echo "  the orders Deployment was scaled"; exit 1; }
[[ -z $(k get deployment orders -o jsonpath='{.metadata.labels.patched}') ]] || { echo "  the orders Deployment was patched"; exit 1; }
! k get configmap evidence >/dev/null 2>&1 || { echo "  a ConfigMap was created"; exit 1; }
echo "  the orders pod and Deployment are as they were; no ConfigMap was created"
