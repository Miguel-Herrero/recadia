#!/usr/bin/env bash
# Removes the pull request environment: deletes the kind cluster and everything in it. Safe to run
# when there is no cluster.
# Usage: scripts/env/down.sh <kind binary>      (ENV_CLUSTER names the cluster, default recadia-env)
set -euo pipefail
kind="${1:?usage: down.sh <kind>}"
cluster="${ENV_CLUSTER:-recadia-env}"
if "$kind" get clusters 2>/dev/null | grep -qx "$cluster"; then
  "$kind" delete cluster --name "$cluster"
else
  echo "env-down: no cluster $cluster"
fi
