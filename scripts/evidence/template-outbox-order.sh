#!/usr/bin/env bash
# AC: two events for one aggregate, written in sequence with the second carrying an earlier occurred_at, are published in write order; orders and dispatch use the same ordering as the template, with a migration for each.
set -euo pipefail
export GOWORK=off

echo "1) each service has the outbox sequence migration, and publishes by it:"
for dir in platform/template/service services/orders services/dispatch; do
  ls "$dir"/migrations/*_outbox_sequence.sql
  grep -q 'seq' "$dir/migrations/20261221000001_outbox_sequence.sql"
  grep -q 'ORDER BY seq LIMIT' "$dir/internal/adapters/mysql/store.go"
  if grep -q 'ORDER BY occurred_at' "$dir/internal/adapters/mysql/store.go"; then
    echo "$dir still orders by occurred_at"; exit 1
  fi
done

echo "2) a later event with an earlier occurred_at is still published second (real MySQL):"
for dir in platform/template/service services/orders services/dispatch; do
  echo "-- $dir"
  out=$(cd "$dir" && go test -count=1 -run TestOutboxPublishesInWriteOrder -v ./internal/adapters/mysql 2>&1) || { echo "$out"; exit 1; }
  echo "$out" | grep -E '^(--- |ok|FAIL|PASS)'
  # A skipped test proves nothing: Docker must be there.
  if echo "$out" | grep -q -- '--- SKIP'; then echo "test skipped: Docker is required"; exit 1; fi
  echo "$out" | grep -q -- '--- PASS: TestOutboxPublishesInWriteOrder'
done
