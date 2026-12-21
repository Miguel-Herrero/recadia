#!/usr/bin/env bash
# AC: city-view coalesces positions to at most one update per courier per second, so the browser keeps up however often phones report (checked on the wire, in a real SSE connection, and in the view).
set -euo pipefail
export GOWORK=off
svc=services/city-view
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

echo "1) in the view: 30 s of two couriers reporting every 100 ms are sent at most once a second each, the latest position wins, and a courier is never frozen:"
go -C "$svc" test -count=1 -race -v -run 'TestPositionsAreCoalescedToOnePerCourierPerSecond|TestACoalescedPositionIsTheLatestNotTheFirst' ./internal/app/ | grep -E '^(--- |ok )' | sed 's/^/  /'

echo
echo "2) on the wire: 5 couriers report every 50 ms for 3.2 s into a real HTTP server; one browser reads the stream; no courier gets two updates less than a second apart:"
go -C "$svc" test -count=1 -race -v -run 'TestPositionsReachTheBrowserAtMostOncePerCourierPerSecond' ./internal/adapters/httpapi/ >"$work/wire.txt" 2>&1 || { sed 's/^/  /' "$work/wire.txt"; exit 1; }
grep -E 'reports became|^(--- |ok )' "$work/wire.txt" | sed 's/^/  /'
if grep -q -- '--- SKIP' "$work/wire.txt"; then echo "  skipped"; exit 1; fi

echo
echo "3) the check can fail: without the throttle the same tests fail:"
mkdir "$work/mut"
cp -R "$svc/." "$work/mut/"
perl -pi -e 's/now\.Sub\(c\.lastSent\) < v\.set\.Throttle/false/' "$work/mut/internal/app/view.go"
if cmp -s "$svc/internal/app/view.go" "$work/mut/internal/app/view.go"; then echo "  the mutation did not apply: update this script"; exit 1; fi
if go -C "$work/mut" test -count=1 -run 'TestPositionsAreCoalescedToOnePerCourierPerSecond|TestPositionsReachTheBrowserAtMostOncePerCourierPerSecond' ./internal/app/ ./internal/adapters/httpapi/ >"$work/mut.txt" 2>&1; then
  echo "  a view without a throttle passed"; exit 1
fi
grep -q -- '--- FAIL: TestPositions' "$work/mut.txt" || { echo "  it failed, but not on the assertion:"; cat "$work/mut.txt"; exit 1; }
echo "  a view that sends every position fails them"
