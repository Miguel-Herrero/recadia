#!/usr/bin/env bash
# AC: go-arch-lint enforces the hexagonal layering; a domain importing an adapter fails.
set -euo pipefail
arch="$PWD/platform/archlint/go-arch-lint.yml"
fx="$PWD/tools/archlint/testdata"
# Fixtures are standalone modules outside the workspace.
check() { GOWORK=off go -C tools tool go-arch-lint check --project-path "$fx/$1" --arch-file "$arch" --output-color=false; }
echo "1) good fixture must pass:"
check good | tail -1
echo "2) bad fixture (domain imports an adapter) must fail:"
if out=$(check bad 2>&1); then
  echo "unexpected: bad fixture passed"
  exit 1
fi
grep "shouldn't depend on" <<<"$out"
echo "bad fixture failed as expected"
