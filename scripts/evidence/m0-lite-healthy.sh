#!/usr/bin/env bash
# AC: the lite profile starts with one command and every service reports healthy.
set -euo pipefail
compose=(docker compose -f platform/lite/compose.yaml --env-file "${ENV_FILE:-.env.example}")
echo "platform: $(uname -s) $(uname -m)"
make --no-print-directory up
echo
echo "services:"
"${compose[@]}" ps --format 'table {{.Service}}\t{{.Image}}\t{{.Status}}'
unhealthy=$("${compose[@]}" ps --format '{{.Service}} {{.Health}}' | awk '$2 != "healthy"')
if [[ -n "$unhealthy" ]]; then
  echo "not healthy: $unhealthy"
  exit 1
fi
echo
echo "versions:"
"${compose[@]}" exec -T mysql mysql --version
"${compose[@]}" exec -T redis-queue valkey-server --version
"${compose[@]}" exec -T nats wget -qO- http://127.0.0.1:8222/varz | grep -m1 '"version"'
"${compose[@]}" exec -T s3 weed version
echo
echo "S3 bucket:"
"${compose[@]}" exec -T s3 sh -c 'echo s3.bucket.list | weed shell -master=127.0.0.1:9333 2>/dev/null' | grep -w "${S3_BUCKET:-recadia}"
echo
echo "Redis roles (cache must not persist, queue must, and never evict):"
"${compose[@]}" exec -T redis-cache valkey-cli config get appendonly | paste -sd' ' -
"${compose[@]}" exec -T redis-queue valkey-cli config get appendonly | paste -sd' ' -
"${compose[@]}" exec -T redis-queue valkey-cli config get maxmemory-policy | paste -sd' ' -
echo
echo "Grafana datasources (Prometheus, Loki and Tempo, with logs linked to traces):"
"${compose[@]}" exec -T lgtm curl -sf -u admin:admin http://127.0.0.1:3000/api/datasources | python3 -c '
import json, sys
ds = json.load(sys.stdin)
for d in ds:
    jd = d.get("jsonData", {})
    links = [k for k in ("derivedFields", "tracesToLogsV2", "tracesToMetrics") if jd.get(k)]
    print("  %-12s uid=%-12s links=%s" % (d["type"], d["uid"], links))
missing = {"prometheus", "loki", "tempo"} - {d["type"] for d in ds}
assert not missing, f"missing datasources: {missing}"
'
