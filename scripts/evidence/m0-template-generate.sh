#!/usr/bin/env bash
# AC: make new-service generates a service that builds, lints, passes the
# architecture check and its tests, without any change.
set -euo pipefail
export GOWORK=off
make --no-print-directory tools
root="$PWD"
tmp="$(mktemp -d)"
trap 'chmod -R u+w "$tmp"; rm -rf "$tmp"' EXIT
svc="$tmp/courier-eta"

echo "1) generate:"
scripts/new-service.sh courier-eta "$svc"
(cd "$svc" && find . -type f -not -name go.sum | sort | sed 's#^\./#  #')

echo "2) no trace of the template is left:"
if grep -rn "platform/template" "$svc"; then exit 1; fi
grep -n 'const serviceName' "$svc/cmd/courier-eta/config.go"
head -2 "$svc/go.mod"
grep -n 'go build' "$svc/Dockerfile" | grep -F './cmd/courier-eta'

echo "3) build:"
(cd "$svc" && go build ./... && go vet ./...)
echo "ok"

echo "4) lint (golangci-lint and httptimeout):"
(cd "$svc" && "$root/bin/golangci-lint-v2.16.0" run --config "$root/.golangci.yml" ./... && "$root/bin/httptimeout" ./...)
echo "ok"

echo "5) architecture:"
go -C tools tool go-arch-lint check --project-path "$svc" --output-color=false

echo "6) tests that need no infrastructure:"
(cd "$svc" && go test -short -race -count=1 ./...)
