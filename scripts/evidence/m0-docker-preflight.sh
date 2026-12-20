#!/usr/bin/env bash
# AC: make up fails at once, with a hint, when Docker is not reachable, and
# says which Docker it uses when it is.
set -euo pipefail
echo "1) with the Docker in use:"
scripts/docker-check.sh | sed 's/^/  /'

echo
echo "2) with a socket that does not exist, make up must fail fast and say what to do:"
start=$(date +%s)
if out=$(DOCKER_HOST=unix:///nonexistent/docker.sock make --no-print-directory up 2>&1); then
  echo "unexpected: make up passed"
  exit 1
fi
took=$(( $(date +%s) - start ))
sed 's/^/  /' <<<"$out" | head -6
grep -q 'Docker is not reachable' <<<"$out" || { echo "failed for another reason"; exit 1; }
(( took < 15 )) || { echo "took ${took}s, not fast"; exit 1; }
echo "  failed in ${took}s, before compose started"
