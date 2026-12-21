#!/usr/bin/env bash
# AC: a browser that connects or reconnects to city-view is given the current state (last position per courier, open orders) within 2 s, and a restarted view knows the city again from the bus before it is ready.
set -euo pipefail
export GOWORK=off
svc=services/city-view
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

# run_tests <package> <regexp>: the tests must run and pass; one that is skipped proves nothing.
run_tests() {
  local out="$work/out.txt"
  go -C "$svc" test -count=1 -race -v -run "$2" "$1" >"$out" 2>&1 || { sed 's/^/  /' "$out"; echo "  FAILED"; exit 1; }
  grep -E '^(--- |ok )' "$out" | sed 's/^/  /'
  if grep -qE '^\s*--- SKIP' "$out"; then echo "  a test was skipped (is Docker running?)"; exit 1; fi
}

echo "1) a browser that connects gets the map settings and the whole city, within 2 s, in the first two events:"
run_tests ./internal/adapters/httpapi/ 'TestAConnectingBrowserGetsTheMapSettingsAndTheCityWithinTwoSeconds'

echo
echo "2) one that reconnects after the network dropped sees what happened while it was away (an order delivered, new ones, a courier who moved), within 2 s:"
run_tests ./internal/adapters/httpapi/ 'TestAReconnectingBrowserSeesWhatHappenedWhileItWasAway'

echo
echo "3) a courier whose latest position the throttle was still holding is in the snapshot with that position, and nothing is lost between the snapshot and the first change:"
run_tests ./internal/app/ 'TestANewBrowserSeesTheCurrentStateNotAnEmptyMap'

echo
echo "4) a view started after the city was busy rebuilds it from the history on a real NATS JetStream, and follows live events (needs Docker):"
run_tests ./internal/adapters/natsfeed/ 'TestAStartedViewKnowsTheCityFromTheBusHistoryAndFollowsItLive|TestAViewWaitsForStreamsThatAppearLater'

echo
echo "5) the check can fail: a view that held nothing would be caught by the same assertions:"
# Mutation: the snapshot built empty must make test 1 fail.
mkdir "$work/mut"
cp -R "$svc/." "$work/mut/"
perl -0pi -e 's/snap := domain\.Snapshot\{Couriers: make\(\[\]domain\.CourierView, 0, len\(v\.couriers\)\), Orders: make\(\[\]domain\.OrderView, 0, len\(v\.orders\)\)\}/snap := domain.Snapshot{}\n\tv.couriers, v.orders = map[string]*courier{}, map[string]*domain.OrderView{}/' "$work/mut/internal/app/view.go"
if cmp -s "$svc/internal/app/view.go" "$work/mut/internal/app/view.go"; then echo "  the mutation did not apply: update this script"; exit 1; fi
if go -C "$work/mut" test -count=1 -run 'TestAConnectingBrowserGetsTheMapSettingsAndTheCityWithinTwoSeconds' ./internal/adapters/httpapi/ >"$work/mut.txt" 2>&1; then
  echo "  an empty snapshot passed the test"; exit 1
fi
grep -q -- '--- FAIL: TestAConnectingBrowser' "$work/mut.txt" || { echo "  it failed, but not on the assertion:"; cat "$work/mut.txt"; exit 1; }
echo "  an empty snapshot fails it, as it should"
