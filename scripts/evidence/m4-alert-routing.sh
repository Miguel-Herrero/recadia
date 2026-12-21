#!/usr/bin/env bash
# AC: a firing alert reaches Mailpit in two minutes with name, severity, service and runbook, resolution is mailed, one problem is one message, and firing alerts are readable as JSON.
set -euo pipefail
source scripts/lib/lite-prometheus.sh

AM="http://127.0.0.1:${ALERTMANAGER_PORT:-9093}"
MP="http://127.0.0.1:${MAILPIT_UI_PORT:-8025}"
RUNBOOK="https://miguel-herrero.github.io/recadia/runbooks/service-down/"
trap 'lite_compose start orders >/dev/null 2>&1 || true; curl -sf -X DELETE "$MP/api/v1/messages" >/dev/null 2>&1 || true' EXIT

# On any failure, print the newest messages as Mailpit stored them (headers and MIME parts), so the log shows what was sent.
dump_raw() {
  echo "---- raw messages in Mailpit ----"
  curl -sf "$MP/api/v1/messages?limit=5" | python3 -c '
import json, sys, urllib.request
mp = sys.argv[1]
for m in json.load(sys.stdin)["messages"]:
    print("== " + m["ID"] + " | " + m["Subject"])
    print(urllib.request.urlopen(mp + "/api/v1/message/" + m["ID"] + "/raw").read().decode("utf-8", "replace"))' "$MP" 2>&1 || echo "(could not read Mailpit)"
}
fail() { echo "FAIL: $*"; dump_raw; exit 1; }
wait_for() { # <description> <timeout seconds> <command...>
  local what="$1" limit="$2"; shift 2
  local start=$SECONDS
  until eval "$*"; do
    (( SECONDS - start < limit )) || { echo "  timed out after ${limit}s: $what"; return 1; }
    sleep 2
  done
  echo "  $what (after $((SECONDS - start))s)"
}
# The helpers filter subjects themselves: Mailpit's search tokenises "[FIRING:1]" in ways a bare word may not match.
mail_with() { # <subject fragment>...: prints the text of the newest message whose subject has all of them, else nothing
  curl -sf "$MP/api/v1/messages?limit=500" | python3 -c '
import json, sys, urllib.request
mp, frags = sys.argv[1], sys.argv[2:]
for m in json.load(sys.stdin)["messages"]:
    if all(f in m["Subject"] for f in frags):
        print(json.load(urllib.request.urlopen(mp + "/api/v1/message/" + m["ID"]))["Text"])
        break' "$MP" "$@"
}
# count_with <subject fragment>...: messages whose subject has all of them. Always name the service, so real alerts of the stack are never counted.
count_with() { curl -sf "$MP/api/v1/messages?limit=500" | python3 -c 'import json,sys; print(sum(1 for m in json.load(sys.stdin)["messages"] if all(f in m["Subject"] for f in sys.argv[1:])))' "$@"; }
probe_mails() { count_with ServiceDown "in evidence-probe"; }
other_mails() { count_with ServiceDown "in evidence-other"; }
subject_with() { curl -sf "$MP/api/v1/messages?limit=500" | python3 -c '
import json, sys
for m in json.load(sys.stdin)["messages"]:
    if all(f in m["Subject"] for f in sys.argv[1:]):
        print(m["Subject"])
        break' "$@"; }
# post_alert <job> <instance> <starts-at> [ends-at]: an alert shaped like ServiceDown's
post_alert() {
  python3 - "$AM" "$RUNBOOK" "$@" <<'PY'
import json, sys, urllib.request
am, runbook, job, instance, starts = sys.argv[1:6]
alert = {"labels": {"alertname": "ServiceDown", "severity": "page", "job": job, "instance": instance},
         "annotations": {"summary": f"{job}: no metrics received for 3 minutes (evidence probe).", "runbook_url": runbook},
         "startsAt": starts}
if len(sys.argv) > 6:
    alert["endsAt"] = sys.argv[6]
req = urllib.request.Request(am + "/api/v2/alerts", json.dumps([alert]).encode(), {"Content-Type": "application/json"})
urllib.request.urlopen(req).read()
PY
}
now() { python3 -c 'import datetime; print(datetime.datetime.now(datetime.timezone.utc).isoformat())'; }
ago() { python3 -c 'import datetime, sys; print((datetime.datetime.now(datetime.timezone.utc)-datetime.timedelta(seconds=int(sys.argv[1]))).isoformat())' "$1"; }

echo "1) the lite profile is up, and Prometheus delivers to Alertmanager:"
make --no-print-directory up >/dev/null
curl -sf "$MP/api/v1/messages" -X DELETE >/dev/null
active() { prom_get /api/v1/alertmanagers | python3 -c 'import json,sys; sys.exit(0 if json.load(sys.stdin)["data"]["activeAlertmanagers"] else 1)'; }
wait_for "Prometheus sees an active Alertmanager" 60 active

echo
echo "2) a firing alert reaches the mailbox in under two minutes, with everything a person needs:"
start=$SECONDS
post_alert evidence-probe a "$(now)"
wait_for "a message about ServiceDown arrived" 120 '[[ $(probe_mails) -ge 1 ]]'
(( SECONDS - start <= 120 )) || fail "took longer than two minutes"
body=$(mail_with 'FIRING' 'ServiceDown' 'evidence-probe')
[[ -n $body ]] || fail "the ServiceDown message has an empty text part"
echo "$body" | sed 's/^/    | /'
for want in "ServiceDown" "Severity: page" "Service: evidence-probe" "Runbook: $RUNBOOK"; do
  grep -qF "$want" <<<"$body" || fail "the message does not contain: $want"
done
subj=$(subject_with FIRING ServiceDown evidence-probe)
echo "  subject: $subj"
for want in ServiceDown page evidence-probe; do
  grep -qF "$want" <<<"$subj" || fail "the subject does not name alert, severity and service ($want missing)"
done

echo
echo "3) more series of the same problem and a repeated firing add no message:"
before=$(probe_mails)
for i in b c d; do post_alert evidence-probe "$i" "$(now)"; done
wait_for "the group is notified once for its new members" 90 '[[ $(probe_mails) -gt $before ]]'
settled=$(probe_mails)
sleep 5
[[ $(probe_mails) -eq $settled ]] || fail "one problem sent more than one message in a round"
# The same alerts again, unchanged, three group intervals long: nothing new before repeat_interval.
for round in 1 2 3; do
  for i in a b c d; do post_alert evidence-probe "$i" "$(now)"; done
  sleep 35
done
[[ $(probe_mails) -eq $settled ]] || fail "a repeated firing sent another message within the hour"
[[ $((settled - before)) -eq 1 ]] || fail "three new series of one problem sent $((settled - before)) messages, not one"
echo "  four series, one group: one message for the three new ones, none for repeats"
curl -sf "$AM/api/v2/status" | python3 -c '
import json, sys
cfg = json.load(sys.stdin)["config"]["original"]
assert "repeat_interval: 1h" in cfg, "repeat_interval is not 1h"
assert "alertname" in cfg and "job" in cfg, "grouping is not by alert and service"
print("  configuration: grouped by alertname, job, service; repeat_interval 1h")' || fail "Alertmanager configuration"
other=$(other_mails)
post_alert evidence-other a "$(now)"
wait_for "a different service gets its own message" 90 '[[ $(other_mails) -gt $other ]]'

echo
echo "4) the firing alerts are readable as JSON at $AM/api/v2/alerts:"
curl -sf "$AM/api/v2/alerts?active=true&silenced=false" | python3 -c '
import json, sys
alerts = json.load(sys.stdin)
probes = [a for a in alerts if a["labels"].get("job", "").startswith("evidence-")]
assert len(probes) >= 5, f"expected the probe alerts, got {len(probes)}"
a = probes[0]
for key in ("alertname", "severity", "job"):
    assert key in a["labels"], key
assert a["annotations"]["runbook_url"], "no runbook"
assert a["status"]["state"] == "active"
print("  %d firing alerts, e.g. %s severity=%s job=%s runbook=%s" % (len(alerts), a["labels"]["alertname"], a["labels"]["severity"], a["labels"]["job"], a["annotations"]["runbook_url"]))' ||
  fail "the firing alerts are not readable as JSON"

echo
echo "5) when the alert resolves a second message says so:"
# Compute the timestamps first: a failing helper inside "$(...)" would otherwise be ignored.
earlier=$(ago 120) || fail "could not compute the start time"
ended=$(now) || fail "could not compute the end time"
[[ -n $earlier && -n $ended ]] || fail "empty timestamps"
for i in a b c d; do post_alert evidence-probe "$i" "$earlier" "$ended"; done
post_alert evidence-other a "$earlier" "$ended"
wait_for "a RESOLVED message arrived for each of the two services" 90 '[[ $(count_with RESOLVED ServiceDown "in evidence-probe") -ge 1 && $(count_with RESOLVED ServiceDown "in evidence-other") -ge 1 ]]'
body=$(mail_with 'RESOLVED' 'ServiceDown' 'evidence-probe')
[[ -n $body ]] || fail "the resolution message has an empty text part"
echo "$body" | sed 's/^/    | /'
grep -q "RESOLVED: ServiceDown" <<<"$body" || fail "the resolution message does not name the alert"
grep -qF "Service: evidence-probe" <<<"$body" || fail "the resolution message does not name the service"

echo
echo "6) end to end, a real alert from Prometheus: stopping orders makes ServiceDown reach the mailbox:"
curl -sf -X DELETE "$MP/api/v1/messages" >/dev/null
reporting() { [[ $(prom_query 'target_info{job="orders"}') -ge 1 ]]; }
wait_for "orders reports to Prometheus" 120 reporting
lite_compose stop orders >/dev/null
# Only the orders series counts: other ServiceDown series may already be firing in an idle city (#97).
# The rule needs three minutes of silence first, so allow that and its evaluation before the two-minute clock starts.
orders_firing() {
  prom_get /api/v1/alerts | python3 -c '
import json, sys
a = json.load(sys.stdin)["data"]["alerts"]
sys.exit(0 if any(x["labels"].get("alertname") == "ServiceDown" and x["labels"].get("job") == "orders" and x["state"] == "firing" for x in a) else 1)'
}
wait_for "ServiceDown for orders fires in Prometheus" 480 orders_firing
fired=$SECONDS
wait_for "its message names orders" 120 '[[ $(count_with FIRING ServiceDown "in orders") -ge 1 ]]'
echo "  message ${SECONDS}s - ${fired}s after the alert fired"
(( SECONDS - fired <= 120 )) || fail "the real alert took longer than two minutes to reach the mailbox"
mail_with 'FIRING' 'ServiceDown' 'in orders' | grep -qF "Runbook: $RUNBOOK" || fail "the real message has no runbook link"
lite_compose start orders >/dev/null
wait_for "the resolution of the real alert is mailed" 420 '[[ $(count_with RESOLVED ServiceDown "in orders") -ge 1 ]]'

echo "PASS"
