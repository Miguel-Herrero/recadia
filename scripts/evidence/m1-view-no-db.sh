#!/usr/bin/env bash
# AC: data reaches the browser by events and Server-Sent Events only; city-view has no database access (no driver linked in, no database in its configuration, and the page uses only the event stream).
set -euo pipefail
export GOWORK=off
svc=services/city-view

# A driver or client of any store this repository uses, in the dependency graph of a binary. The
# package database/sql itself is what opens a database; its subpackage database/sql/driver is only
# interfaces, which the UUID library implements for convenience and any binary may link.
stores='^database/sql$|go-sql-driver|go-redis|redis/go-redis|hibiken/asynq|mysql'
deps_with_store() { go -C "$1" list -deps "$2" | grep -E "$stores" || true; }

echo "0) control: the same check does find the database in orders, so an empty answer means something:"
control=$(deps_with_store services/orders ./cmd/orders)
[[ -n "$control" ]] || { echo "  the check finds no database in orders: it proves nothing"; exit 1; }
echo "$control" | head -3 | sed 's/^/  found in orders: /'

echo
echo "1) no database or store client is linked into the city-view binary (go list -deps):"
found=$(deps_with_store "$svc" ./cmd/city-view)
[[ -z "$found" ]] || { echo "$found" | sed 's/^/  LINKED: /'; exit 1; }
echo "  none of: $stores"

echo
echo "2) its module does not even require one:"
if grep -nE 'go-sql-driver|go-redis|asynq|mysql' "$svc/go.mod"; then exit 1; fi
echo "  go.mod: no driver"

echo
echo "3) nothing in its code or its lite configuration points at a database:"
if grep -rnE 'database/sql|MYSQL_DSN|REDIS_|sql\.Open' "$svc" --include='*.go' --include=Dockerfile --include='*.md'; then
  echo "  a reference to a database"; exit 1
fi
block=$(awk '/^  city-view:/{on=1; print; next} on && /^  [a-z]/{exit} on && /^volumes:/{exit} on{print}' platform/lite/compose.yaml)
[[ -n "$block" ]] || { echo "  city-view is not in platform/lite/compose.yaml"; exit 1; }
if grep -niE 'mysql|redis|dsn' <<<"$block"; then echo "  its compose entry mentions a database"; exit 1; fi
grep -q '127.0.0.1:' <<<"$block" || { echo "  its port is not published on the loopback"; exit 1; }
echo "  compose entry: bus and telemetry only, published on 127.0.0.1"

echo
echo "4) the page reads the event stream and nothing else (EventSource; no fetch, XMLHttpRequest, web socket):"
go -C "$svc" test -count=1 -run 'TestThePageLoadsTheMapAndReadsOnlyTheStream|TestOnlyReadsAreAccepted' ./internal/adapters/httpapi/ | sed 's/^/  /'

echo
echo "5) what it does read is the three streams of the bus, and it creates none of them:"
grep -nE 'OrdersStream|DispatchStream|PositionsStream' "$svc/internal/adapters/natsfeed/natsfeed.go" | head -3 | sed 's/^/  /'
if grep -rnE 'CreateOrUpdateStream|CreateStream|\.Publish|PublishMsg' "$svc" --include='*.go' --exclude='*_test.go'; then
  echo "  the service creates streams or publishes"; exit 1
fi
echo "  no stream created, nothing published"
