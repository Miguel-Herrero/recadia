# shellcheck shell=bash disable=SC2034
# A seeded incident (docs/reference/incident-catalog.md#seeded-incidents). Sourced by
# scripts/incident.sh; see courier-location-down.sh for the variables and functions.
#
# The message bus stops and one order is placed: it is saved, but its announcement cannot
# leave the outbox. The order is cancelled when the incident stops, so nothing stays open.
INCIDENT_SECTION="Queues, events and background work"
INCIDENT_CATALOG_ROW="Items stuck where nothing watches"
INCIDENT_CAUSE="The message bus (nats) was stopped and an order was placed: its change sits unannounced in the orders outbox."
INCIDENT_ALERT="OrdersOutboxOldestEntryTooOld"
INCIDENT_ALERT_LABELS='{"job":"orders"}'
INCIDENT_FIRES_WITHIN=420
INCIDENT_RESOLVES_WITHIN=420

incident_start() {
  incident_compose stop nats >/dev/null
  incident_place_order "bus-down" madrid
}

incident_stop() {
  incident_compose start nats >/dev/null
  incident_wait_healthy nats
  incident_cancel_order "$1"
}
