#!/usr/bin/env bash
# AC: the lite Prometheus loads every file in platform/alerts/rules/, and a rule with a syntax error makes make up fail.
set -euo pipefail
source scripts/lib/lite-prometheus.sh
broken=platform/alerts/rules/zz-broken.rules.yml
cleanup() { rm -f "$broken"; }
trap cleanup EXIT

echo "1) make up loads every rule file into the lite Prometheus:"
make --no-print-directory up
for f in platform/alerts/rules/*.yml; do
  name=$(basename "$f")
  prom_get /api/v1/rules | grep -q "/etc/recadia/rules/$name" || { echo "  $name is not loaded"; exit 1; }
  echo "  loaded: $name"
done
want=$(grep -hE '^\s*- alert: ' platform/alerts/rules/*.yml | sed 's/.*alert: *//' | sort -u)
for a in $want; do
  prom_get /api/v1/rules | grep -q "\"name\":\"$a\"" || { echo "  alert $a is not known to Prometheus"; exit 1; }
done
echo "  every alert of the rule files is known to Prometheus: $(echo $want)"

echo
echo "2) a rule with a syntax error makes make up fail:"
printf 'groups:\n  - name: broken\n    rules:\n      - alert: Broken\n        expr: up ==\n' >"$broken"
if make --no-print-directory up >/tmp/lite-broken.log 2>&1; then
  echo "  make up succeeded with a broken rule"; exit 1
fi
tail -5 /tmp/lite-broken.log
echo "  make up failed, as it should"

echo
echo "3) and Prometheus itself refuses it, so nothing starts with the file in place (the promtool pre-check bypassed):"
if docker compose -f platform/lite/compose.yaml --env-file "${ENV_FILE:-.env.example}" up -d --force-recreate --wait --wait-timeout 60 lgtm >/tmp/lite-broken2.log 2>&1; then
  echo "  lgtm became healthy with a broken rule file"; exit 1
fi
echo "  lgtm did not become healthy"

echo
echo "4) removing the file and running make up again recovers:"
rm -f "$broken"
make --no-print-directory up >/dev/null
prom_get /api/v1/rules | grep -q '/etc/recadia/rules/service-down.rules.yml'
echo "  recovered"
