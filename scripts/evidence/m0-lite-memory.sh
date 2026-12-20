#!/usr/bin/env bash
# AC: memory used at idle by the lite profile is measured.
set -euo pipefail
idle="${IDLE_SECONDS:-60}"
echo "platform: $(uname -s) $(uname -m); measuring after ${idle}s idle"
make --no-print-directory up >/dev/null
sleep "$idle"
ids=$(docker compose -f platform/lite/compose.yaml --env-file "${ENV_FILE:-.env.example}" --profile services ps -q)
stats=$(docker stats --no-stream --format '{{.Name}} {{.MemUsage}}' $ids)
awk '
  function mib(v,   u, n) { u = v; gsub(/[0-9.]/, "", u); n = v + 0
    if (u == "KiB") return n / 1024; if (u == "GiB") return n * 1024; if (u == "B") return n / 1048576; return n }
  { m = mib($2); total += m; printf "  %-28s %6.0f MiB\n", $1, m }
  END { printf "TOTAL_MIB=%.0f\n", total }' <<<"$stats"
