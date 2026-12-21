# shellcheck shell=bash disable=SC2034
# A seeded incident (docs/reference/incident-catalog.md#seeded-incidents). Sourced by
# scripts/incident.sh; see courier-location-down.sh for the variables and functions.
#
# One accepted order waits for a courier while none exists (an idle lite city has no
# couriers). The order is cancelled when the incident stops.
INCIDENT_SECTION="Queues, events and background work"
INCIDENT_CATALOG_ROW="Items stuck where nothing watches"
INCIDENT_CAUSE="An order was accepted while no courier was available, so it waits in dispatch with nobody to offer it to."
INCIDENT_ALERT="DispatchUnassignedOrderTooOld"
INCIDENT_ALERT_LABELS='{"city":"madrid"}'
# 600 s over the threshold, 2 minutes of "for", the evaluation and metric export intervals.
INCIDENT_FIRES_WITHIN=900
INCIDENT_RESOLVES_WITHIN=300

incident_start() {
  incident_place_order "no-couriers" madrid accepted
}

incident_stop() { incident_cancel_order "$1"; }
