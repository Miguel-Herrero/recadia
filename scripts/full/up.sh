#!/usr/bin/env bash
# Brings up the full profile: a k3d cluster where Argo CD deploys Recadia from gitops/ (ADR 0021).
#   1. the cluster (k3s, no ingress controller, no load balancer);
#   2. one image per service in services/, built from this checkout and loaded into the node;
#   3. Argo CD (platform/argocd) and the git remote inside the cluster, and Argo Rollouts
#      (platform/rollouts), the canary releases' controller (ADR 0022);
#   4. HEAD of this checkout pushed to that remote: what is committed is what is deployed;
#   5. the root application (gitops/bootstrap/local.yaml), the only thing applied by hand;
#   6. waits until every Argo CD application is synced and healthy.
# Idempotent: an existing cluster is reused, the repository is pushed again, Argo CD does the rest.
# Usage: scripts/full/up.sh <k3d binary>
#   FULL_CLUSTER      cluster name (default recadia-full)
#   K3S_IMAGE         the k3s image of the nodes (set by the Makefile)
#   ENV_FILE          env file with MYSQL_ROOT_PASSWORD (default .env.example: a laptop-only value)
#   FULL_WAIT         seconds to wait for everything to be synced and healthy (default 900)
#   FULL_SKIP_BUILD=1 reuses the recadia-<service>:full images already in the local Docker
#   FULL_MIRROR_PORT  local port used to push to the in-cluster git remote (default 19418)
set -euo pipefail
k3d="${1:?usage: up.sh <k3d>}"
root="$(cd "$(dirname "$0")/../.." && pwd)"
cluster="${FULL_CLUSTER:-recadia-full}"
ctx="k3d-$cluster"
k3s_image="${K3S_IMAGE:?set by the Makefile}"
wait_s="${FULL_WAIT:-900}"
mirror_port="${FULL_MIRROR_PORT:-19418}"
ns=recadia

for tool in docker kubectl git; do
  command -v "$tool" >/dev/null || { echo "full-up: $tool is required and not on the PATH" >&2; exit 1; }
done

# The cluster must not share a Docker host with other work (docs/operations/local-platform.md).
if [[ "$(uname)" == Darwin && "${DOCKER_HOST:-}" != *"/.colima/${COLIMA_PROFILE:-recadia}/"* && "${FULL_ANY_DOCKER:-}" != 1 ]]; then
  cat >&2 <<MSG
full-up: DOCKER_HOST does not point at the Colima profile "${COLIMA_PROFILE:-recadia}" (${DOCKER_HOST:-unset}).
The full profile keeps a cluster running, so it stays apart from other work:
  export DOCKER_HOST="unix://\$HOME/.colima/${COLIMA_PROFILE:-recadia}/docker.sock"
MSG
  exit 2
fi

set -a; source "${ENV_FILE:-$root/.env.example}"; set +a
: "${MYSQL_ROOT_PASSWORD:?set in the env file}"

k() { kubectl --context "$ctx" "$@"; }

echo "full-up: cluster $cluster ($k3s_image)"
clusters="$("$k3d" cluster list --no-headers 2>/dev/null | awk '{print $1}' || true)"
if grep -qx "$cluster" <<<"$clusters"; then
  echo "  already exists, reusing it"
  "$k3d" cluster start "$cluster" >/dev/null 2>&1 || true
else
  # No ingress, no service load balancer and no k3d load balancer: nothing here is reached from outside
  # (ingress with TLS is out of scope), and each of them would cost memory.
  "$k3d" cluster create "$cluster" --image "$k3s_image" --servers 1 --agents 0 --no-lb --wait --timeout 240s \
    --k3s-arg "--disable=traefik@server:*" --k3s-arg "--disable=servicelb@server:*" \
    --kubeconfig-update-default --kubeconfig-switch-context=false
fi

echo "full-up: images from this checkout (one per directory in services/ with a Dockerfile)"
images=()
for dir in "$root"/services/*/; do
  [[ -f "$dir/Dockerfile" ]] || continue
  name="$(basename "$dir")"
  image="recadia-$name:full"
  if [[ "${FULL_SKIP_BUILD:-}" != 1 ]]; then
    docker build --quiet --build-arg VERSION="${GITHUB_SHA:-full}" -t "$image" "$dir" >/dev/null
  fi
  images+=("$image")
  echo "  $image"
done
"$k3d" image import --cluster "$cluster" "${images[@]}"

# wait_crds <seconds> <crd>...: poll until each CRD reports Established=True. `kubectl wait` fails at
# once when the CRD exists but its status is not written yet, so it cannot be used right after an apply.
wait_crds() {
  local deadline=$((SECONDS + $1)) crd status
  shift
  for crd in "$@"; do
    while :; do
      status="$(k get "crd/$crd" -o jsonpath='{.status.conditions[?(@.type=="Established")].status}' 2>/dev/null || true)"
      [[ "$status" == "True" ]] && break
      if ((SECONDS >= deadline)); then
        echo "full-up: crd/$crd is not Established after the deadline; status of the CRDs:" >&2
        k get crd "$@" -o jsonpath='{range .items[*]}{.metadata.name}{"\t"}{.status.conditions}{"\n"}{end}' >&2 || true
        exit 1
      fi
      sleep 2
    done
  done
}

echo "full-up: Argo CD and the git remote of the environment"
k create namespace argocd --dry-run=client -o yaml | k apply -f - >/dev/null
# Server-side: some Argo CD custom resource definitions are too big for a client-side apply.
# The first pass can fail on the AppProject, which needs the custom resource definitions it creates.
k apply --server-side --force-conflicts -k "$root/platform/argocd" >/dev/null 2>&1 || true
wait_crds 120 applications.argoproj.io appprojects.argoproj.io
k apply --server-side --force-conflicts -k "$root/platform/argocd" >/dev/null
# The controller refuses to sync without server.secretkey in argocd-secret, which the API server
# writes in a full install and the core install lacks. Random per cluster, kept out of git.
if [[ -z "$(k -n argocd get secret argocd-secret -o jsonpath='{.data.server\.secretkey}')" ]]; then
  key="$(head -c 32 /dev/urandom | base64)"
  k -n argocd patch secret argocd-secret --type merge -p "{\"stringData\":{\"server.secretkey\":\"$key\"}}" >/dev/null
  k -n argocd rollout restart statefulset/argocd-application-controller >/dev/null
fi
for d in $(k -n argocd get deployment -o name); do
  k -n argocd rollout status "$d" --timeout=300s
done
k -n argocd rollout status statefulset/argocd-application-controller --timeout=300s

echo "full-up: Argo Rollouts (platform/rollouts): the canary releases of gitops/ need its custom resources"
k create namespace argo-rollouts --dry-run=client -o yaml | k apply -f - >/dev/null
k apply --server-side --force-conflicts -k "$root/platform/rollouts" >/dev/null
wait_crds 120 rollouts.argoproj.io analysisruns.argoproj.io analysistemplates.argoproj.io
k -n argo-rollouts rollout status deployment/argo-rollouts --timeout=300s

echo "full-up: HEAD of this checkout pushed to the git remote inside the cluster"
if [[ -n "$(git -C "$root" status --porcelain -- gitops platform/k8s platform/argocd services 2>/dev/null)" ]]; then
  echo "  warning: uncommitted changes are not deployed; Argo CD reads what is committed" >&2
fi
pf_log="$(mktemp)"
k -n argocd port-forward svc/gitops-mirror "$mirror_port:9418" >"$pf_log" 2>&1 &
pf_pid=$!
cleanup() { kill "$pf_pid" 2>/dev/null || true; rm -f "$pf_log"; }
trap cleanup EXIT
pushed=0
for _ in $(seq 1 30); do
  kill -0 "$pf_pid" 2>/dev/null || { cat "$pf_log" >&2; echo "full-up: the port-forward to the git remote exited" >&2; exit 1; }
  if git -C "$root" push --quiet --force "git://127.0.0.1:$mirror_port/recadia.git" HEAD:refs/heads/main 2>/dev/null; then
    pushed=1
    break
  fi
  sleep 2
done
[[ $pushed -eq 1 ]] || { cat "$pf_log" >&2; echo "full-up: could not push to the git remote inside the cluster" >&2; exit 1; }
echo "  $(git -C "$root" rev-parse --short HEAD) is on main of git://gitops-mirror.argocd.svc.cluster.local/recadia.git"
cleanup
trap - EXIT

echo "full-up: the MySQL password, then the root application"
# The Secret is the only thing outside git: External Secrets replaces it later (ADR 0021).
k create namespace "$ns" --dry-run=client -o yaml | k apply -f - >/dev/null
k -n "$ns" create secret generic mysql --from-literal=root-password="$MYSQL_ROOT_PASSWORD" \
  --dry-run=client -o yaml | k apply -f - >/dev/null
k apply -f "$root/gitops/bootstrap/local.yaml" >/dev/null

echo "full-up: waiting until every application is synced and healthy (up to ${wait_s}s)"
deadline=$((SECONDS + wait_s))
status=""
while :; do
  status="$(k -n argocd get applications -o jsonpath='{range .items[*]}{.metadata.name}{" "}{.status.sync.status}{" "}{.status.health.status}{"\n"}{end}' 2>/dev/null || true)"
  total=$(grep -c . <<<"$status" || true)
  good=$(grep -cE ' Synced Healthy$' <<<"$status" || true)
  # The root application, and one per file in gitops/envs/local/apps.
  want=$((1 + $(find "$root/gitops/envs/local/apps" -name '*.yaml' | wc -l)))
  if [[ "$total" -eq "$want" && "$good" -eq "$want" ]]; then break; fi
  if (( SECONDS >= deadline )); then
    echo "full-up: not everything became synced and healthy" >&2
    echo "$status" >&2
    k -n argocd get applications -o yaml | grep -E 'message:|phase:' >&2 || true
    k -n "$ns" get pods -o wide >&2 || true
    exit 1
  fi
  sleep 5
done
echo "$status" | sed 's/^/  /'
k -n "$ns" get pods
echo "full-up: ready (kubectl --context $ctx -n $ns ...; make full-ps)"
