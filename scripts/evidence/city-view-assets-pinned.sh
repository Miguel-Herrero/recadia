#!/usr/bin/env bash
# AC: every third-party script and stylesheet the map page loads is served by city-view from files committed with a recorded checksum and an SRI hash, the CSP allows nothing else, and a tampered copy of the MapLibre file does not pass the check a browser makes.
set -euo pipefail
export GOWORK=off
svc=services/city-view
web=$svc/internal/adapters/httpapi/web

echo "1) the page names no host: every script and stylesheet is a path under the service:"
if grep -nEi '(src|href)="(https?:)?//' "$web/index.html"; then
  echo "  the page loads something from another origin"; exit 1
fi
if grep -rniE 'jsdelivr|unpkg|cdnjs|googleapis' "$web" --include=index.html --include=app.js --include=style.css; then
  echo "  a CDN is still referenced"; exit 1
fi
echo "  none"

echo
echo "2) the vendored files match the checksums recorded next to them (sha256):"
( cd "$web/vendor" && shasum -a 256 -c SHA256SUMS ) | sed 's/^/  /'

echo
echo "3) the page's integrity hashes match the served files, the CSP allows only this origin and the tile provider, and a tampered copy fails the integrity check:"
go -C "$svc" test -count=1 -v \
  -run 'TestEveryScriptAndStylesheetIsOurOwnAndPinned|TestVendoredFilesMatchTheirRecordedChecksums|TestTheCSPAllowsOnlyThisServiceAndTheTileProvider' \
  ./internal/adapters/httpapi/ | grep -E '^(--- |ok|FAIL|PASS)' | sed 's/^/  /'

echo
echo "4) control: the check does fail on a changed file (one byte appended to a copy of the script):"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cp "$web/vendor/maplibre-gl.js" "$tmp/maplibre-gl.js"
printf ';' >>"$tmp/maplibre-gl.js"
want=$(grep ' maplibre-gl.js$' "$web/vendor/SHA256SUMS" | cut -d' ' -f1)
got=$(shasum -a 256 "$tmp/maplibre-gl.js" | cut -d' ' -f1)
[[ "$want" != "$got" ]] || { echo "  a changed file has the recorded checksum"; exit 1; }
echo "  recorded $want"
echo "  tampered $got: refused"
