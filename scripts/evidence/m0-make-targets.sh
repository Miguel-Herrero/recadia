#!/usr/bin/env bash
# AC: make lint, make arch and make test run across all Go modules and pass.
set -euo pipefail
echo "modules in the workspace:"
go list -m -f '  {{.Path}}'
make --no-print-directory lint arch test
