#!/usr/bin/env bash
# Fails unless the lite Prometheus has loaded every file in platform/alerts/rules/.
set -euo pipefail
root="$(cd "$(dirname "$0")/../.." && pwd)"
compose=(docker compose -f "$root/platform/lite/compose.yaml" --env-file "${ENV_FILE:?}")

loaded=""
for _ in $(seq 1 30); do
  if loaded=$("${compose[@]}" exec -T lgtm curl -sf http://127.0.0.1:9090/api/v1/rules); then break; fi
  loaded=""; sleep 2
done
[[ -n "$loaded" ]] || { echo "rules-check: Prometheus does not answer"; exit 1; }

missing=0
for f in "$root"/platform/alerts/rules/*.yml; do
  name=$(basename "$f")
  if ! grep -q "/etc/recadia/rules/$name" <<<"$loaded"; then
    echo "rules-check: $name is not loaded by the lite Prometheus"; missing=1
  fi
done
[[ $missing -eq 0 ]] || exit 1
echo "rules-check: every file in platform/alerts/rules/ is loaded"
