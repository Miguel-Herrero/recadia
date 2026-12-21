#!/usr/bin/env bash
# AC: an alert fires on any given-up event, with promtool tests that fire, stay quiet and
# resolve, and a runbook that replays the event in the lite profile.
set -euo pipefail
make --no-print-directory "$PWD/bin/promtool-v3.17.0" >/dev/null
promtool="$PWD/bin/promtool-v3.17.0"
rules=platform/alerts/rules/consumer-given-up.rules.yml
tests=platform/alerts/tests/consumer-given-up.test.yml
runbook=docs/runbooks/consumer-gave-up-on-event.md

echo "1) the rule is valid and reads the metric the consumers emit:"
$promtool check rules "$rules"
grep -q 'alert: ConsumerGaveUpOnEvent' "$rules"
grep -q 'consumer_events_given_up_total' "$rules"
if grep -q 'or vector(0)' <(grep -v '^ *#' "$rules"); then
  echo "  the rule uses or vector(0)"
  exit 1
fi

echo
echo "2) unit tests: fires, stays quiet, resolves:"
$promtool test rules "$tests"
# promtool passes a test with no alerts expected as readily as one with alerts, so check
# that the file really has all three kinds of expectation.
fires=$(grep -c 'exp_labels:' "$tests")
quiet=$(grep -c 'exp_alerts: \[\]' "$tests")
echo "  expectations that fire: $fires, that stay quiet or resolve: $quiet"
[ "$fires" -ge 2 ] && [ "$quiet" -ge 4 ]

echo
echo "3) the runbook exists, is linked from the alert, the index and the site nav:"
url=$(grep -o 'runbook_url: .*' "$rules" | awk '{print $2}')
slug=$(basename "$url")
[ "docs/runbooks/$slug.md" = "$runbook" ]
grep -q 'consumer-gave-up-on-event.md' docs/runbooks/index.md
grep -q 'runbooks/consumer-gave-up-on-event.md' mkdocs.yml
echo "  $url -> $runbook"

echo
echo "4) the runbook replays the event in the lite profile:"
grep -q '^## Replay the event (lite profile)' "$runbook"
grep -q 'nats --server nats://nats:4222 stream get' "$runbook"
grep -q 'nats --server nats://nats:4222 pub' "$runbook"
grep -q -- '--network recadia_default' "$runbook"
# The network the commands name must be the lite compose project's.
grep -q '^name: recadia$' platform/lite/compose.yaml
echo "  stream get, then pub, on the recadia_default network"
