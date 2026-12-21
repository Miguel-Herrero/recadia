#!/usr/bin/env bash
# Functions shared by the canary evidence (m3-canary-promotes, m3-canary-rollback). Source it;
# it expects ctx, ns, k() and work to be set by the caller.
#   wait_for <seconds> <description> <command...>
#   release_orders <tag>        commit a new image tag of orders to the environment's git remote
#   start_load / stop_load      a pod calling orders about 20 times a second from inside the cluster
#   rollout_field <jsonpath>    a field of the orders Rollout
#   new_rs_replicas <hash>      replicas of the ReplicaSet of one pod template
# Nothing here uses kubectl apply or patch: a release is a commit, as in production (ADR 0022).

wait_for() {
  local limit=$1 what=$2; shift 2
  local deadline=$((SECONDS + limit))
  until "$@"; do
    (( SECONDS < deadline )) || { echo "  timed out waiting for: $what" >&2; return 1; }
    sleep 2
  done
  echo "  $what"
}

# release_orders <tag>: the image recadia-orders:<tag> must be on the node already.
release_orders() {
  local tag=$1 port="${FULL_MIRROR_PORT:-19420}" pf f
  kubectl --context "$ctx" -n argocd port-forward svc/gitops-mirror "$port:9418" >/dev/null 2>&1 &
  pf=$!
  for _ in $(seq 1 30); do git ls-remote "git://127.0.0.1:$port/recadia.git" >/dev/null 2>&1 && break; sleep 1; done
  rm -rf "$work/repo"
  git clone -q "git://127.0.0.1:$port/recadia.git" "$work/repo"
  f=gitops/envs/local/services/kustomization.yaml
  sed -i.bak "/recadia\/orders,/s/newTag: [^}]*/newTag: $tag/" "$work/repo/$f"
  rm "$work/repo/$f.bak"
  git -C "$work/repo" diff --stat
  git -C "$work/repo" -c user.name=evidence -c user.email=evidence@example.invalid commit -q -am "chore: release orders as $tag"
  git -C "$work/repo" push -q "git://127.0.0.1:$port/recadia.git" HEAD:refs/heads/main
  kill "$pf" 2>/dev/null || true
}

start_load() {
  # The image is already on the node (NATS runs from it) and has busybox wget. A 404 is a fine answer:
  # it went through the service's HTTP handler, which is what the analysis measures.
  k delete pod canary-load --ignore-not-found >/dev/null
  k run canary-load --image=nats:2.15.4-alpine --restart=Never --command -- \
    sh -c 'while true; do wget -q -T 2 -O /dev/null http://orders:8080/v1/orders/canary-load; sleep 0.05; done' >/dev/null
  k wait --for=condition=Ready pod/canary-load --timeout=120s >/dev/null
  echo "  load: one request every 50 ms to orders, from inside the cluster"
}
stop_load() { k delete pod canary-load --ignore-not-found --wait=false >/dev/null 2>&1 || true; }

# prom_query <promql>: the "result" array of an instant query to the cluster's Prometheus, as JSON,
# asked from a throwaway pod (the node has the image already).
prom_query() {
  local q
  q=$(python3 -I -c 'import sys,urllib.parse; print(urllib.parse.quote(sys.argv[1]))' "$1")
  k run "prom-query-$RANDOM" --rm -i --quiet --restart=Never --image=nats:2.15.4-alpine --command -- \
    wget -q -T 10 -O - "http://prometheus:9090/api/v1/query?query=$q" |
    python3 -I -c 'import json,sys; print(json.dumps(json.load(sys.stdin)["data"]["result"]))'
}

rollout_field() { k get rollout orders -o jsonpath="$1"; }

# new_rs_replicas <pod template hash>: replicas of that ReplicaSet (0 when it is gone).
new_rs_replicas() {
  k get rs "orders-$1" -o jsonpath='{.status.replicas}' 2>/dev/null || echo 0
}
