#!/usr/bin/env bash
# AC: use-case tests run without infrastructure; adapter tests run against real
# MySQL, Redis and NATS in containers.
set -euo pipefail
export GOWORK=off
cd platform/template/service

echo "1) domain and use cases, with no Docker at all (DOCKER_HOST points nowhere):"
DOCKER_HOST=unix:///nonexistent CI= go test -race -count=1 -v ./internal/domain/... ./internal/app/... 2>&1 \
  | grep -E '^(=== RUN|--- (PASS|FAIL|SKIP)|ok|FAIL|PASS)' | grep -v '=== RUN'

echo
echo "2) adapters against containers (CI=true: a missing Docker fails instead of skipping):"
CI=true go test -race -count=1 -v ./internal/adapters/... 2>&1 \
  | grep -E '^(\s*--- (PASS|FAIL|SKIP)|ok|FAIL)'
out=$(CI=true go test -count=1 -v ./internal/adapters/mysql/... ./internal/adapters/asynqtask/... ./internal/adapters/natsbus/... -run . 2>&1 || true)
if grep -q -- '--- SKIP' <<<"$out"; then
  echo "adapter tests were skipped"
  exit 1
fi
