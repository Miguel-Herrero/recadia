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

echo
echo "5) in the lite profile a service gives up on an event, and the runbook's own commands replay it:"
source scripts/lib/template-service.sh
TEMPLATE_ENV=()
pid=""
work="$(mktemp -d)"
trap 'kill "$pid" 2>/dev/null || true; rm -rf "$work"' EXIT
start_template dead_letter_evidence "$work"

# The template's consumer gives up at once on an event that can never succeed: an item created
# without an item id. The log line it writes is what the runbook's "find the event" step reads.
id="dead-letter-$$-$RANDOM"
type=item.created.v1
docker run --rm --network recadia_default natsio/nats-box \
  nats --server nats://nats:4222 pub "items.$type" -H "Event-Type:$type" \
  "{\"id\":\"$id\",\"type\":\"$type\",\"aggregate_id\":\"x\",\"occurred_at\":\"2026-01-01T00:00:00Z\",\"payload\":{}}" >/dev/null

# log_field <event id> <field> [n]: the field of the nth log line (default 1) in which the consumer gave up on the event.
log_field() {
  python3 -I -c '
import json, sys
n = int(sys.argv[4]) if len(sys.argv) > 4 else 1
for line in open(sys.argv[1]):
    try:
        d = json.loads(line)
    except ValueError:
        continue
    if d.get("msg") == "dropping event that can never succeed" and d.get("event_id") == sys.argv[2]:
        n -= 1
        if n == 0:
            print(d[sys.argv[3]])
            break
' "$work/log.json" "$@"
}
waits() { for _ in $(seq 1 100); do [ -n "$(log_field "$id" stream_seq "$1")" ] && return 0; sleep 0.2; done; return 1; }
waits 1 || { echo "  the service never logged giving up on $id"; tail -20 "$work/log.json"; exit 1; }
stream=$(log_field "$id" stream)
seq1=$(log_field "$id" stream_seq)
etype=$(log_field "$id" event_type)
echo "  the service gave up on $id: stream $stream, stream_seq $seq1, event_type $etype"

# The commands come out of the runbook's replay section, one file per fenced sh block, and are run
# with its placeholders filled in as a person would.
awk -v dir="$work" '
  /^## /          { on = ($0 ~ /^## Replay the event/) }
  on && /^ *```sh *$/ { n++; blk = 1; next }
  on && /^ *``` *$/   { blk = 0; next }
  on && blk       { sub(/^    /, ""); print > (dir "/replay-" n ".sh") }
' "$runbook"
[ -s "$work/replay-1.sh" ] && [ -s "$work/replay-2.sh" ]

step1=$(<"$work/replay-1.sh")
step1=${step1//<stream>/$stream}
step1=${step1//<stream_seq>/$seq1}
got=$(bash -c "$step1" 2>/dev/null)
subject=$(python3 -I -c 'import json,sys; print(json.loads(sys.stdin.read())["subject"])' <<<"$got")
data=$(python3 -I -c 'import json,sys; print(json.loads(sys.stdin.read())["data"])' <<<"$got")
echo "  runbook step 1 read the event back from $subject"

step2=$(<"$work/replay-2.sh")
step2=${step2//<subject>/$subject}
step2=${step2//<event_type>/$etype}
step2=${step2//<data>/$data}
bash -c "$step2" >/dev/null
waits 2 || { echo "  the replayed event never reached the consumer again"; tail -20 "$work/log.json"; exit 1; }
seq2=$(log_field "$id" stream_seq 2)
[ "$seq2" != "$seq1" ]
echo "  runbook step 2 replayed it: the consumer received $id again as stream_seq $seq2"

# The service label only exists once Prometheus has scraped the metric, so ask the lite Prometheus
# for the counter with the service's job and the event type. The SDK exports at most every 60 s.
source scripts/lib/lite-prometheus.sh
query="consumer_events_given_up_total{job=\"template\",event_type=\"$etype\"}"
echo "  Prometheus holds $query:"
found=0
for _ in $(seq 1 40); do
  found=$(prom_query "$query" 2>/dev/null || echo 0)
  [ "${found:-0}" -ge 1 ] && break
  sleep 5
done
if [ "${found:-0}" -lt 1 ]; then
  echo "  Prometheus has no series for $query"
  exit 1
fi
echo "  found $found series"
