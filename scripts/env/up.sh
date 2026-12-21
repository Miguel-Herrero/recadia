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
pf_log="$(mktemp)"
pf_pid=""

# fail <what>: say what failed and show what the cluster knows, then stop.
fail() {
  echo "env-up: $1" >&2
  echo "--- port-forward log" >&2
  cat "$pf_log" >&2 || true
  k -n "$ns" get pods -o wide >&2 || true
  echo "--- mysql logs" >&2
  k -n "$ns" logs deploy/mysql --tail=40 >&2 || true
  exit 1
}
cleanup() {
  [[ -n "$pf_pid" ]] && kill "$pf_pid" 2>/dev/null || true
  rm -f "$pf_log"
}
trap cleanup EXIT

# The MySQL image runs a temporary server while it initialises; it can pass the readiness probe
# before the real server accepts logins. Wait for a root login inside the pod.
# Connect over TCP, as the readiness probe does: the image's socket is not the client's default.
logged_in=0
login_err=""
for _ in $(seq 1 60); do
  if login_err="$(k -n "$ns" exec deploy/mysql -- sh -c 'mysql -h127.0.0.1 -uroot -p"$MYSQL_ROOT_PASSWORD" -e "SELECT 1"' 2>&1)"; then
    logged_in=1
    break
  fi
  sleep 2
done
[[ $logged_in -eq 1 ]] || fail "mysql did not accept a root login within 2 minutes; last client error: ${login_err//"$MYSQL_ROOT_PASSWORD"/***}"

k -n "$ns" port-forward svc/mysql "$pf_port:3306" >"$pf_log" 2>&1 &
pf_pid=$!
listening=0
for _ in $(seq 1 30); do
  kill -0 "$pf_pid" 2>/dev/null || fail "the port-forward to mysql exited"
  if (exec 3<>"/dev/tcp/127.0.0.1/$pf_port") 2>/dev/null; then
    listening=1
    break
  fi
  sleep 1
done
[[ $listening -eq 1 ]] || fail "nothing listens on 127.0.0.1:$pf_port after 30 seconds"

for dir in "$root"/services/*/migrations; do
  [[ -d "$dir" ]] || continue
  db=recadia
  if [[ -f "$dir/lite-database" ]]; then
    db="$(tr -d '[:space:]' <"$dir/lite-database")"
    [[ "$db" =~ ^[a-z][a-z0-9_]*$ ]] || { echo "env-up: $dir/lite-database must hold a database name" >&2; exit 1; }
    k -n "$ns" exec deploy/mysql -- sh -c "mysql -h127.0.0.1 -uroot -p\"\$MYSQL_ROOT_PASSWORD\" -e 'CREATE DATABASE IF NOT EXISTS \`$db\`'" \
      || fail "could not create database $db"
  fi
  applied=0
  for attempt in 1 2 3 4 5; do
    if out="$("$atlas" migrate apply --dir "file://$dir" \
      --url "mysql://root:${MYSQL_ROOT_PASSWORD}@127.0.0.1:$pf_port/$db" 2>&1)"; then
      applied=1
      break
    fi
    echo "  atlas attempt $attempt failed for $db, retrying" >&2
    sleep 3
  done
  if [[ $applied -ne 1 ]]; then
    echo "${out//"$MYSQL_ROOT_PASSWORD"/***}" >&2
    fail "atlas could not apply ${dir#"$root"/} to $db"
  fi
  echo "  ${dir#"$root"/} -> $db"
done
kill "$pf_pid" 2>/dev/null || true
pf_pid=""
trap - EXIT
rm -f "$pf_log"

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
