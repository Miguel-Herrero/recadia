# shellcheck shell=bash disable=SC2034
# A seeded incident (docs/reference/incident-catalog.md#seeded-incidents). Sourced by
# scripts/incident.sh, which writes the ground truth; this file only breaks and mends.
#
# Variables: INCIDENT_SECTION and INCIDENT_CATALOG_ROW name the catalog row it seeds,
# INCIDENT_CAUSE is the ground truth, INCIDENT_ALERT must fire within INCIDENT_FIRES_WITHIN
# seconds of the start, and resolve within INCIDENT_RESOLVES_WITHIN seconds of the stop.
# Functions: incident_start and incident_stop; both may set INCIDENT_DETAIL (a string).
INCIDENT_SECTION="Traffic, capacity and real time"
INCIDENT_CATALOG_ROW="Critical path depends on a non-critical service"
INCIDENT_CAUSE="The courier-location container was stopped, so the service stopped reporting and answering."
INCIDENT_ALERT="ServiceDown"
INCIDENT_ALERT_LABELS='{"job":"courier-location"}'
INCIDENT_FIRES_WITHIN=420
INCIDENT_RESOLVES_WITHIN=420

incident_start() { incident_compose stop courier-location >/dev/null; }

incident_stop() { incident_compose start courier-location >/dev/null; }
