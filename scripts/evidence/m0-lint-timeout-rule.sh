#!/usr/bin/env bash
# AC: an outbound http.Client without a timeout fails the lint, proven by a fixture.
set -euo pipefail
make --no-print-directory tools
echo "1) analyzer unit tests (good and bad cases):"
go -C tools test -count=1 ./httptimeout/
echo "2) the fixture with &http.Client{} must fail:"
bin="$PWD/bin/httptimeout"
# Fixtures are standalone modules outside the workspace.
if out=$(cd tools/httptimeout/testdata/fixture && GOWORK=off "$bin" ./... 2>&1); then
  echo "unexpected: fixture passed"
  exit 1
fi
echo "$out"
grep -q 'http.Client without Timeout' <<<"$out"
echo "fixture failed as expected"
