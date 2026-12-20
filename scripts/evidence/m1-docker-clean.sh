#!/usr/bin/env bash
# AC: make docker-clean empties Docker's build cache and dangling images without
# touching running containers, volumes or tagged images, and on macOS refuses a
# Docker daemon that is not Recadia's Colima profile.
set -euo pipefail
make --no-print-directory up >/dev/null
running() { docker ps --format '{{.Names}}' | sort; }
before_containers="$(running)"
before_volumes="$(docker volume ls -q | sort)"
before_tagged="$(docker images --filter dangling=false -q | sort -u)"
echo "1) a build leaves cache behind:"
docker build -q -t recadia-docker-clean-probe - >/dev/null <<'DOCKERFILE'
FROM busybox
RUN echo probe > /probe
DOCKERFILE
docker rmi -f recadia-docker-clean-probe >/dev/null
echo "  build cache before: $(docker system df --format '{{if eq .Type "Build Cache"}}{{.Size}}{{end}}' | tr -d '\n')"
echo
echo "2) make docker-clean:"
make --no-print-directory docker-clean | sed 's/^/  /'
cache="$(docker buildx du 2>/dev/null | awk '/^Total:/ {print $2}')"
echo "  build cache after: ${cache:-0B}"
[[ "${cache:-0B}" == 0B ]] || { echo "  FAILED: build cache left"; exit 1; }
echo
echo "3) running containers, volumes and tagged images are untouched:"
[[ "$(running)" == "$before_containers" ]] || { echo "  FAILED: containers changed"; exit 1; }
[[ "$(docker volume ls -q | sort)" == "$before_volumes" ]] || { echo "  FAILED: volumes changed"; exit 1; }
[[ -z "$(comm -23 <(echo "$before_tagged") <(docker images --filter dangling=false -q | sort -u))" ]] || { echo "  FAILED: a tagged image was removed"; exit 1; }
echo "  ok: $(wc -l <<<"$before_containers" | tr -d ' ') containers, $(wc -l <<<"$before_volumes" | tr -d ' ') volumes, every tagged image"
if [[ "$(uname)" == Darwin ]]; then
  echo
  echo "4) on macOS it refuses another Docker daemon:"
  if DOCKER_HOST="unix://$HOME/.colima/default/docker.sock" scripts/docker-clean.sh 2>/dev/null; then
    echo "  FAILED: it ran against the default profile"; exit 1
  fi
  echo "  ok: refused the default profile"
fi
