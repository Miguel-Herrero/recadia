#!/usr/bin/env bash
# AC: each transition is published once as orders.order.<state>.v1, also when the process dies (SIGKILL) between saving the change and publishing it, or between publishing and marking it published.
set -euo pipefail
source scripts/lib/orders-service.sh
pid=""
work="$(mktemp -d)"
trap 'kill "$pid" 2>/dev/null || true; rm -rf "$work"' EXIT
orders_setup orders_evidence_outbox "$work"

# The ORDERS stream outlives this script, so count what this run adds to it.
before=$(stream_messages)
echo "messages in the ORDERS stream before: $before"

echo "1) the relay sleeps for a minute, so nothing is published; the process is killed after saving:"
orders_start RELAY_INTERVAL=60s
a=$(order_in_state outbox-a delivered)   # placed, accepted, preparing, picked_up, delivered: 5 events
b=$(order_in_state outbox-b cancelled)   # placed, cancelled: 2 events
expected=7
saved=$(mysql_query "SELECT COUNT(*) FROM outbox")
echo "events saved: $saved (expected $expected, from the calls this script made)"
[[ "$saved" == "$expected" ]]
orders_kill
echo "killed with SIGKILL"
[[ "$(mysql_query "SELECT COUNT(*) FROM outbox WHERE published_at IS NULL")" == "$expected" ]]
[[ "$(( $(stream_messages) - before ))" == 0 ]] || { echo "something was published before the kill"; exit 1; }
echo "stream grew by 0: nothing was announced yet"

echo "2) the process restarts and announces what was saved, once each:"
orders_start RELAY_INTERVAL=200ms
for _ in $(seq 1 50); do
  [[ "$(mysql_query "SELECT COUNT(*) FROM outbox WHERE published_at IS NULL")" == 0 ]] && break
  sleep 0.2
done
grew=$(( $(stream_messages) - before ))
echo "stream grew by $grew (expected $expected)"
[[ "$grew" == "$expected" ]]

echo "3) restarting again announces nothing more:"
orders_kill
orders_start RELAY_INTERVAL=200ms
sleep 1
grew=$(( $(stream_messages) - before ))
echo "stream grew by $grew (expected $expected)"
[[ "$grew" == "$expected" ]]

echo "4) the types announced are the states the orders went through:"
types=$(mysql_query "SELECT event_type FROM outbox WHERE aggregate_id IN ('$a','$b') ORDER BY occurred_at, event_type" | sort | uniq -c | sed 's/^ *//')
echo "$types"
[[ "$(echo "$types" | wc -l | tr -d ' ')" == 6 ]]
for t in placed accepted preparing picked_up delivered cancelled; do echo "$types" | grep -q "orders.order.$t.v1" || { echo "no event for $t"; exit 1; }; done

echo "5) dying between publishing and marking: the bus keeps one copy (real MySQL and NATS):"
(cd services/orders && go test -count=1 -run TestRelayDyingBetweenPublishAndMarkStillAnnouncesOnce -v ./internal/adapters/mysql) 2>&1 | grep -E '^(--- |ok|FAIL|PASS)'
