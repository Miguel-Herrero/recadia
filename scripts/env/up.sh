#!/usr/bin/env bash
# Brings up the pull request environment: a kind cluster running every service in services/ from
# images built out of this checkout, with the infrastructure they need, migrated, and waits until
# everything is ready. Idempotent: an existing cluster is reused and updated.
# Usage: scripts/env/up.sh <kind binary> <atlas binary>
#   ENV_CLUSTER   cluster name (default recadia-env)
#   ENV_FILE      env file with MYSQL_ROOT_PASSWORD (default .env.example: a laptop-only value)
#   ENV_WAIT      seconds to wait for readiness (default 300)
#   ENV_SKIP_BUILD=1 reuses the recadia-<service>:env images already in the local Docker
set -euo pipefail
kind="${1:?usage: up.sh <kind> <atlas>}"
atlas="${2:?usage: up.sh <kind> <atlas>}"
root="$(cd "$(dirname "$0")/../.." && pwd)"
cluster="${ENV_CLUSTER:-recadia-env}"
ns=recadia
wait_s="${ENV_WAIT:-300}"
export ATLAS_NO_UPDATE_NOTIFIER=1

for tool in docker kubectl; do
  command -v "$tool" >/dev/null || { echo "env-up: $tool is required and not on the PATH" >&2; exit 1; }
done
set -a; source "${ENV_FILE:-$root/.env.example}"; set +a
: "${MYSQL_ROOT_PASSWORD:?set in the env file}"

k() { kubectl --context "kind-$cluster" "$@"; }

echo "env-up: cluster $cluster"
if "$kind" get clusters 2>/dev/null | grep -qx "$cluster"; then
  echo "  already exists, reusing it"
else
  "$kind" create cluster --name "$cluster" --wait 120s
fi

echo "env-up: images from this checkout (one per directory in services/ with a Dockerfile)"
for dir in "$root"/services/*/; do
  [[ -f "$dir/Dockerfile" ]] || continue
  name="$(basename "$dir")"
  image="recadia-$name:env"
  if [[ "${ENV_SKIP_BUILD:-}" != 1 ]]; then
    docker build --quiet --build-arg VERSION="${GITHUB_SHA:-env}" -t "$image" "$dir" >/dev/null
  fi
  "$kind" load docker-image --name "$cluster" "$image"
  echo "  $image loaded"
done

echo "env-up: infrastructure and services"
k create namespace "$ns" --dry-run=client -o yaml | k apply -f - >/dev/null
k -n "$ns" create secret generic mysql --from-literal=root-password="$MYSQL_ROOT_PASSWORD" \
  --dry-run=client -o yaml | k apply -f - >/dev/null
k apply -k "$root/platform/k8s/overlays/kind" >/dev/null
k -n "$ns" rollout status deployment/mysql --timeout="${wait_s}s"

echo "env-up: migrations of every services/*/migrations"
pf_port="${ENV_MYSQL_PORT:-13306}"
k -n "$ns" port-forward svc/mysql "$pf_port:3306" >/dev/null 2>&1 &
pf_pid=$!
trap 'kill "$pf_pid" 2>/dev/null || true' EXIT
for _ in $(seq 1 30); do
  (exec 3<>"/dev/tcp/127.0.0.1/$pf_port") 2>/dev/null && break
  sleep 1
done
for dir in "$root"/services/*/migrations; do
  [[ -d "$dir" ]] || continue
  db=recadia
  if [[ -f "$dir/lite-database" ]]; then
    db="$(tr -d '[:space:]' <"$dir/lite-database")"
    [[ "$db" =~ ^[a-z][a-z0-9_]*$ ]] || { echo "env-up: $dir/lite-database must hold a database name" >&2; exit 1; }
    k -n "$ns" exec deploy/mysql -- sh -c "mysql -uroot -p\"\$MYSQL_ROOT_PASSWORD\" -e 'CREATE DATABASE IF NOT EXISTS \`$db\`'" 2>/dev/null
  fi
  "$atlas" migrate apply --dir "file://$dir" \
    --url "mysql://root:${MYSQL_ROOT_PASSWORD}@127.0.0.1:$pf_port/$db" >/dev/null
  echo "  ${dir#"$root"/} -> $db"
done
kill "$pf_pid" 2>/dev/null || true
trap - EXIT

echo "env-up: waiting until every deployment is available (up to ${wait_s}s)"
# A service that started before its database existed restarts with a back-off: ask it to start
# again now that the schema is there.
for dir in "$root"/services/*/; do
  [[ -f "$dir/Dockerfile" ]] && k -n "$ns" rollout restart "deployment/$(basename "$dir")" >/dev/null
done
failed=0
for d in $(k -n "$ns" get deployment -o name); do
  k -n "$ns" rollout status "$d" --timeout="${wait_s}s" || failed=1
done
if [[ $failed -ne 0 ]]; then
  k -n "$ns" get pods -o wide || true
  k -n "$ns" describe pods | tail -80 || true
  echo "env-up: not everything became ready" >&2
  exit 1
fi
k -n "$ns" get pods
echo "env-up: ready (kubectl --context kind-$cluster -n $ns ...)"
