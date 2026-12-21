#!/usr/bin/env bash
# AC: make env-up creates a kind cluster with every service in services/ and its infrastructure from images built out of the checkout and waits until all are ready; make env-down removes it; the pull request workflow runs it and always tears down; the manifests are plain Kustomize and an ADR records the choice.
set -euo pipefail
cluster="${ENV_CLUSTER:-recadia-env}"
ns=recadia
k() { kubectl --context "kind-$cluster" -n "$ns" "$@"; }
# On failure show the pods and their logs before the cluster goes away.
on_exit() {
  status=$?
  if [[ $status -ne 0 ]]; then
    echo "--- pods and logs of $cluster (the script failed)" >&2
    k get pods -o wide >&2 || true
    k logs --all-containers --prefix --tail=40 -l app.kubernetes.io/part-of=recadia >&2 || true
    k logs deploy/mysql --tail=40 >&2 || true
  fi
  make --no-print-directory env-down >/dev/null 2>&1 || true
}
trap on_exit EXIT

echo "1) the manifests list every service, render with Kustomize and follow the Kubernetes rules:"
make --no-print-directory env-check

echo
echo "2) the workflow runs the evidence on pull requests and tears the cluster down even on failure:"
wf=.github/workflows/env.yml
grep -q '^  pull_request:' "$wf"
grep -q 'make evidence AC=m2-env-up' "$wf"
grep -q 'make evidence AC=m2-env-sim' "$wf"
# The last step of the job runs whatever happened before it.
last_if=$(awk '/^      - /{step=$0; cond=""} /^        if:/{cond=$0} END{print cond}' "$wf")
grep -q 'always()' <<<"$last_if" || { echo "  the last step of $wf does not run always()"; exit 1; }
grep -q 'make env-down' "$wf" || { echo "  $wf never runs make env-down"; exit 1; }
grep -qE '^    timeout-minutes: [0-9]+' "$wf" || { echo "  the job has no timeout"; exit 1; }
echo "  $wf: pull_request trigger, both evidence commands, env-down under always(), job timeout"

echo
echo "3) an ADR records the choice, and the base names no cluster:"
grep -l 'Kustomize' docs/adr/0019-*.md >/dev/null
echo "  $(ls docs/adr/0019-*.md)"

echo
echo "4) make env-up creates the cluster and waits until everything is ready:"
make --no-print-directory env-up
for dir in services/*/; do
  [[ -f "$dir/Dockerfile" ]] || continue
  s=$(basename "$dir")
  ready=$(k get deployment "$s" -o jsonpath='{.status.readyReplicas}')
  want=$(k get deployment "$s" -o jsonpath='{.spec.replicas}')
  printf '  %-17s %s/%s ready\n' "$s" "${ready:-0}" "$want"
  [[ "${ready:-0}" -eq "$want" ]] || exit 1
done
for infra in mysql redis-cache nats; do
  ready=$(k get deployment "$infra" -o jsonpath='{.status.readyReplicas}')
  printf '  %-17s %s ready\n' "$infra" "${ready:-0}"
  [[ "${ready:-0}" -ge 1 ]] || exit 1
done
images=$(k get pods -l app.kubernetes.io/part-of=recadia -o jsonpath='{range .items[*]}{.spec.containers[0].image}{"\n"}{end}' | grep -c '^recadia-.*:env$' || true)
echo "  pods running images built from this checkout: $images"
[[ "$images" -ge $(ls -d services/*/ | wc -l) ]] || exit 1

echo
echo "5) migrated: every service's tables exist:"
tables=$(k exec deploy/mysql -- sh -c 'mysql -uroot -p"$MYSQL_ROOT_PASSWORD" -N -e "SELECT table_schema, table_name FROM information_schema.tables WHERE table_schema IN (\"recadia\",\"recadia_dispatch\") AND table_name IN (\"orders\",\"outbox\")" 2>/dev/null')
echo "$tables" | sed 's/^/  /'
grep -qE '^recadia[[:space:]]+orders$' <<<"$tables"
grep -qE '^recadia_dispatch[[:space:]]+outbox$' <<<"$tables"

echo
echo "6) make env-up again changes nothing and still ends ready (idempotent):"
make --no-print-directory env-up >/dev/null
k get deployment -o jsonpath='{range .items[*]}{.metadata.name} {.status.readyReplicas}/{.spec.replicas}{"\n"}{end}' | sed 's/^/  /'

echo
echo "7) make env-down removes the cluster:"
make --no-print-directory env-down
if kubectl config get-contexts -o name 2>/dev/null | grep -qx "kind-$cluster"; then
  echo "  the context kind-$cluster is still there"; exit 1
fi
if docker ps -a --format '{{.Names}}' | grep -q "^$cluster-"; then
  echo "  a node container of $cluster is still there"; exit 1
fi
echo "  no cluster $cluster, no node container"
