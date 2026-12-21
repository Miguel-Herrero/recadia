#!/usr/bin/env bash
# AC: make up PROFILE=full creates a k3d cluster where Argo CD deploys every service and its infrastructure from gitops/ until every application is synced and healthy; migrations run in the cluster before the services; evening-smoke delivers its orders with the lite thresholds; make down PROFILE=full removes it; the lite profile is unchanged; the memory and an ADR are written down.
set -euo pipefail
export GOWORK=off
cluster="${FULL_CLUSTER:-recadia-full}"
ctx="k3d-$cluster"
ns=recadia
port="${FULL_SIM_PORT:-18083}"
work="$(mktemp -d)"
pf_pid=""
k() { kubectl --context "$ctx" -n "$ns" "$@"; }
cleanup() {
  status=$?
  if [[ $status -ne 0 ]]; then
    echo "--- applications and pods of $cluster (the script failed)" >&2
    kubectl --context "$ctx" -n argocd get applications >&2 || true
    k get pods -o wide >&2 || true
    k logs --all-containers --prefix --tail=30 -l app.kubernetes.io/part-of=recadia >&2 || true
  fi
  [[ -z "$pf_pid" ]] || kill "$pf_pid" 2>/dev/null || true
  rm -rf "$work"
  [[ "${FULL_KEEP:-}" == 1 ]] || make --no-print-directory down PROFILE=full >/dev/null 2>&1 || true
}
trap cleanup EXIT

json() { python3 -c 'import json,sys; d=json.load(sys.stdin)
for k in sys.argv[1].split("."): d=d[k]
print(d)' "$1"; }

echo "1) the configuration of the environment lists every service and migration, and the lite profile is unchanged:"
make --no-print-directory full-check
# Captured first: grep -q closing the pipe early would kill make with SIGPIPE under pipefail.
plan=$(make -n up PROFILE=lite); grep -q 'docker compose' <<<"$plan"
plan=$(make -n up); grep -q 'docker compose' <<<"$plan"
plan=$(make -n up PROFILE=full); grep -q 'scripts/full/up.sh' <<<"$plan"
! make -n up PROFILE=other >/dev/null 2>&1
echo "  make up is the lite profile by default; PROFILE=full is the k3d one; anything else is refused"

echo
echo "2) make up PROFILE=full: a cluster with Argo CD, every application synced and healthy:"
make --no-print-directory up PROFILE=full
kubectl --context "$ctx" -n argocd get applications -o jsonpath='{range .items[*]}{.metadata.name}{" "}{.status.sync.status}{" "}{.status.health.status}{"\n"}{end}' | tee "$work/apps.txt" | sed 's/^/  /'
[[ $(grep -c . "$work/apps.txt") -ge 3 ]]
! grep -qvE ' Synced Healthy$' "$work/apps.txt"
for dir in services/*/; do
  [[ -f "$dir/Dockerfile" ]] || continue
  s=$(basename "$dir")
  # A service released as a canary (ADR 0022) runs its pods under a Rollout; its Deployment is kept at 0.
  kind=deployment
  if k get rollout "$s" >/dev/null 2>&1; then kind=rollout; fi
  ready=$(k get "$kind" "$s" -o jsonpath='{.status.readyReplicas}')
  want=$(k get "$kind" "$s" -o jsonpath='{.spec.replicas}')
  [[ "$want" -ge 1 ]] || { echo "  $s wants $want replicas"; exit 1; }
  printf '  %-17s %s/%s ready\n' "$s" "${ready:-0}" "$want"
  [[ "${ready:-0}" -eq "$want" ]] || exit 1
done
for infra in mysql redis-cache nats; do
  [[ "$(k get deployment "$infra" -o jsonpath='{.status.readyReplicas}')" -ge 1 ]]
  echo "  $infra ready"
done
managers="$(k get deployment orders -o jsonpath='{.metadata.managedFields[*].manager}' | tr ' ' '\n')"
grep -qx argocd-controller <<<"$managers" || { echo "  orders was not applied by argocd-controller"; exit 1; }
echo "  the Deployments were applied by Argo CD (argocd-controller)"

echo
echo "3) migrations ran inside the cluster, before the services:"
for dir in services/*/migrations; do
  [[ -d "$dir" ]] || continue
  s=$(basename "$(dirname "$dir")")
  done_at=$(k get job "migrate-$s" -o jsonpath='{.status.completionTime}')
  created=$(k get deployment "$s" -o jsonpath='{.metadata.creationTimestamp}')
  echo "  migrate-$s completed $done_at; deployment $s created $created"
  [[ "$(k get job "migrate-$s" -o jsonpath='{.status.succeeded}')" == 1 ]]
  [[ ! "$done_at" > "$created" ]] || { echo "  the Deployment $s was created before its migrations finished"; exit 1; }
done
tables=$(k exec deploy/mysql -- sh -c 'mysql -h127.0.0.1 -uroot -p"$MYSQL_ROOT_PASSWORD" -N -e "SELECT table_schema, table_name FROM information_schema.tables WHERE table_schema IN (\"recadia\",\"recadia_dispatch\") AND table_name IN (\"orders\",\"outbox\")"')
echo "$tables" | sed 's/^/  /'
grep -qE '^recadia[[:space:]]+orders$' <<<"$tables"
grep -qE '^recadia_dispatch[[:space:]]+outbox$' <<<"$tables"

echo
echo "4) evening-smoke in the full profile (about 3 minutes):"
kubectl --context "$ctx" -n "$ns" port-forward svc/city-sim "$port:8080" >/dev/null 2>&1 &
pf_pid=$!
for _ in $(seq 1 30); do curl -sf "http://127.0.0.1:$port/readyz" >/dev/null && break; sleep 1; done
SIM_URL="http://127.0.0.1:$port" scripts/sim.sh evening-smoke | tee "$work/sim.txt"
summary=$(sed -n 's/^SUMMARY //p' "$work/sim.txt")
[[ -n "$summary" ]] || { echo "  the run printed no summary"; exit 1; }
placed=$(json orders.placed <<<"$summary")
echo "   the thresholds of the lite evidence (m1-sim-end-to-end):"
for s in placed accepted offered picked_up delivered; do
  n=$(json "orders.$s" <<<"$summary")
  printf '  %-10s %s\n' "$s" "$n"
  [[ "$n" -ge 20 ]] || { echo "  only $n orders reached $s: too few for the scenario"; exit 1; }
  [[ "$n" -eq "$placed" ]] || { echo "  $n of $placed orders reached $s"; exit 1; }
done
[[ $(json failures <<<"$summary") -eq 0 ]] || { echo "  calls to the services failed"; exit 1; }
run=$(json run <<<"$summary")
rows=$(k exec deploy/mysql -- sh -c \
  "mysql -h127.0.0.1 -uroot -p\"\$MYSQL_ROOT_PASSWORD\" recadia -N -e \"SELECT state, COUNT(*) FROM orders WHERE idempotency_key LIKE '${run}-%' GROUP BY state\"")
echo "$rows" | sed 's/^/  /'
[[ "$(awk '$1 == "delivered" {print $2}' <<<"$rows")" == "$placed" ]] || { echo "  not every order is delivered in the orders database"; exit 1; }
kill "$pf_pid" 2>/dev/null || true; pf_pid=""

echo
echo "5) the memory is measured and an ADR records the choices:"
grep -q '^### Memory of the full profile' docs/operations/local-platform.md
grep -l 'k3d' docs/adr/0021-*.md >/dev/null
grep -q 'Argo CD' docs/adr/0021-*.md
echo "  $(ls docs/adr/0021-*.md)"

echo
echo "6) make down PROFILE=full removes the cluster:"
make --no-print-directory down PROFILE=full
contexts="$(kubectl config get-contexts -o name 2>/dev/null || true)"
if grep -qx "$ctx" <<<"$contexts"; then echo "  the context $ctx is still there"; exit 1; fi
containers="$(docker ps -a --format '{{.Names}}')"
if grep -q "^k3d-$cluster-" <<<"$containers"; then echo "  a container of $cluster is still there"; exit 1; fi
echo "  no cluster $cluster, no container"
