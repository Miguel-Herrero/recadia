#!/usr/bin/env bash
# Prints what the running full profile uses, for docs/operations/local-platform.md: the memory of the
# k3d node container (everything: k3s, Argo CD, MySQL, the services) and, per pod, the working set
# from the metrics API of k3s. Run it after `make up PROFILE=full`, once the cluster has been idle
# for a minute.
# Usage: scripts/full/memory.sh      (FULL_CLUSTER names the cluster, default recadia-full)
set -euo pipefail
cluster="${FULL_CLUSTER:-recadia-full}"
ctx="k3d-$cluster"
node="k3d-$cluster-server-0"
docker inspect "$node" >/dev/null 2>&1 || { echo "memory: no node container $node; run make up PROFILE=full" >&2; exit 1; }

echo "node container $node ($(uname -m)):"
docker stats --no-stream --format '  {{.MemUsage}} ({{.MemPerc}} of the Docker VM)' "$node"
echo
echo "pods (working set):"
# The metrics API takes a minute to have numbers after a pod starts.
for _ in $(seq 1 12); do
  if kubectl --context "$ctx" top pods -A --no-headers >/dev/null 2>&1; then break; fi
  sleep 10
done
kubectl --context "$ctx" top pods -A --no-headers | sort -k1,1 -k2,2 | awk '{printf "  %-12s %-52s %s\n", $1, $2, $4; split($4, a, "Mi"); total += a[1]} END {printf "  total of pods: %d Mi\n", total}'
