#!/usr/bin/env bash
# AC: an event that always fails is given up on after MaxDeliver attempts and shows up in a
# metric labelled with the service and event type; the template and every service that
# consumes events use it.
set -euo pipefail
export GOWORK=off

echo "1) every bus consumer counts the events it gives up on (template and services):"
found=0
for f in $(find platform/template/service services -path '*adapters/natsbus/natsbus.go'); do
  if grep -q 'func Consume(' "$f"; then
    found=$((found + 1))
    grep -q 'GivenUpMetric' "$f" && grep -q 'countGivenUp(ctx, givenUp, cfg, e.Type, reasonMaxDeliveries)' "$f" || {
      echo "  $f consumes events but does not count the ones it gives up on"
      exit 1
    }
    echo "  $f: counts"
  fi
done
if [ "$found" -lt 2 ]; then
  echo "  expected the template and dispatch at least, found $found"
  exit 1
fi
# A durable consumer (one with an attempt limit) created outside natsbus would be missed by
# the loop above. Ordered consumers (city-view's feed) never acknowledge or redeliver, so
# they have no attempts to run out and are not covered.
other=$(grep -rlE 'MaxDeliver|CreateOrUpdateConsumer|AckExplicitPolicy' --include=*.go platform/template/service services | grep -v 'adapters/natsbus/' | grep -v '_test.go' | grep -v 'cmd/.*/main.go' || true)
if [ -n "$other" ]; then
  echo "  durable consumer outside the natsbus adapter:"
  echo "$other"
  exit 1
fi

echo
echo "2) an always-failing event is given up on after MaxDeliver attempts and counted by event type"
echo "   (CI=true: a missing Docker fails instead of skipping):"
for dir in platform/template/service services/dispatch; do
  out=$(cd "$dir" && CI=true go test -race -count=1 -v -run 'TestConsumerCountsEventsItGivesUpOn' ./internal/adapters/natsbus/ 2>&1) || {
    echo "$out"
    exit 1
  }
  if grep -q -- '--- SKIP' <<<"$out"; then
    echo "  $dir: the test was skipped"
    exit 1
  fi
  grep -E '^(--- PASS|ok)' <<<"$out" | sed "s#^#  $dir: #"
done
