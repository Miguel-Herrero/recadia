#!/usr/bin/env bash
# Removes the full profile: deletes the k3d cluster and everything in it (Argo CD, the services,
# the data). Safe to run when there is no cluster.
# Usage: scripts/full/down.sh <k3d binary>      (FULL_CLUSTER names the cluster, default recadia-full)
set -euo pipefail
k3d="${1:?usage: down.sh <k3d>}"
cluster="${FULL_CLUSTER:-recadia-full}"
clusters="$("$k3d" cluster list --no-headers 2>/dev/null | awk '{print $1}' || true)"
if grep -qx "$cluster" <<<"$clusters"; then
  "$k3d" cluster delete "$cluster"
else
  echo "full-down: no cluster $cluster"
fi
