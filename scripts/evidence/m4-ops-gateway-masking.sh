#!/usr/bin/env bash
# AC: no answer of the ops gateway, over HTTP or MCP, in its logs or in its audit log, holds a customer reference, a courier reference, a drop-off location or free text in clear; a call without a caller and an issue or alert is refused; and every call, refused or not, is written to the audit log with caller, purpose, operation, arguments and number of rows, and is not answered when it cannot be written.
set -euo pipefail
source scripts/lib/lite-prometheus.sh
set -a; source "${ENV_FILE:-.env.example}"; set +a
source scripts/lib/ops-gateway.sh
mcp="$OPS_BASE/mcp"
client=scripts/lib/mcp_client.py
work=$(mktemp -d)
restore_audit() { platform/lite/ops-gateway-init.sh >/dev/null 2>&1 || true; }
cleanup() { restore_audit; [[ -n "${seeded:-}" ]] && forget_dispatch "$seeded"; rm -rf "$work"; }
trap cleanup EXIT
fail() { echo "  $*"; exit 1; }

n=$RANDOM
customer="customer-clear-$n-secret"
customer2="other-customer-clear-$n-secret"
reason="call me on 555-0100 about the gate code $n"
courier_a="courier-clear-$n-A" courier_b="courier-clear-$n-B"
lat=40.43217 lng=-3.68123
caller="agent:evidence-$n" purpose="issue:$((100000 + n))"

echo "1) the data: orders with personal data in clear, one of them cancelled with a free-text reason, and an assigned order with offers:"
ops_start_lite
id=$(new_order "$customer" $lat $lng)
id_again=$(new_order "$customer" $lat $lng)
id_other=$(new_order "$customer2" $lat $lng)
move_order "$id" cancelled "$reason"
seeded="ops-evidence-$n-$(date +%s)"
seed_dispatch "$seeded" "$courier_a" "$courier_b"
sleep 2
echo "  orders $id (cancelled), $id_again (same customer), $id_other (another customer); dispatch order $seeded"
stored=$(mysql_root_q "SELECT customer_id, dropoff_lat, cancel_reason FROM recadia.orders WHERE id = '$id'")
grep -q "$customer" <<<"$stored" && grep -q "$reason" <<<"$stored" || fail "the orders service does not hold the data in clear (nothing to mask?): $stored"
echo "  the database holds them in clear: $(head -c 90 <<<"$stored")…"

echo
echo "2) every answer, over HTTP and over MCP, is masked:"
: >"$work/answers"
http() { r=$(ops_call "$OPS_BASE" "$1" "$caller" "$purpose" "$2"); [[ "${r%% *}" == 200 ]] || fail "$1 $2 -> $r"; echo "${r#* }" | tee -a "$work/answers"; }
mcp_call() { "$client" "$mcp" call "$1" "$(python3 -I -c 'import json, sys; a = json.loads(sys.argv[3]); a.update(caller=sys.argv[1], purpose=sys.argv[2]); print(json.dumps(a))' "$caller" "$purpose" "$2")" | tee -a "$work/answers"; }
order_answer=$(http get_order "{\"order_id\":\"$id\"}")
again_answer=$(http get_order "{\"order_id\":\"$id_again\"}")
other_answer=$(http get_order "{\"order_id\":\"$id_other\"}")
http list_orders_in_state_longer_than '{"state":"cancelled","older_than":"1s"}' >/dev/null
http list_orders_in_state_longer_than '{"state":"placed","older_than":"1s"}' >/dev/null
dispatch_answer=$(http get_dispatch_history "{\"order_id\":\"$seeded\"}")
mcp_call get_order "{\"order_id\":\"$id\"}" >/dev/null
mcp_call list_orders_in_state_longer_than '{"state":"cancelled","older_than":"1s"}' >/dev/null
mcp_call get_dispatch_history "{\"order_id\":\"$seeded\"}" >/dev/null
for clear in "$customer" "$customer2" "$reason" "555-0100" "gate code" "$courier_a" "$courier_b" "$lat" "$lng"; do
  ! grep -qF -- "$clear" "$work/answers" || fail "'$clear' is in an answer"
done
echo "  $(wc -l <"$work/answers" | tr -d ' ') answers checked: no customer reference, courier reference, free text or exact location in any"

echo
echo "3) and what is shown is still useful:"
ops_field "$order_answer" "d['rows'][0]['customer'].startswith('cust_')" | grep -qx True || fail "no customer pseudonym: $order_answer"
[[ $(ops_field "$order_answer" "d['rows'][0]['customer']") == $(ops_field "$again_answer" "d['rows'][0]['customer']") ]] || fail "the same customer got two pseudonyms"
[[ $(ops_field "$order_answer" "d['rows'][0]['customer']") != $(ops_field "$other_answer" "d['rows'][0]['customer']") ]] || fail "two customers got one pseudonym"
echo "  the same customer is the same pseudonym ($(ops_field "$order_answer" "d['rows'][0]['customer']")) and another customer is another"
ops_field "$order_answer" "d['rows'][0]['dropoff_area']['lat'] == 40.43 and d['rows'][0]['dropoff_area']['lng'] == -3.68" | grep -qx True || fail "the drop-off was not coarsened to the area: $order_answer"
echo "  the drop-off is the area, not the point: $(ops_field "$order_answer" "d['rows'][0]['dropoff_area']")"
ops_field "$order_answer" "d['rows'][0]['cancel_reason'] == '[free text hidden: ${#reason} characters]'" | grep -qx True || fail "the reason is not hidden as expected: $order_answer"
echo "  the reason is only a length: $(ops_field "$order_answer" "d['rows'][0]['cancel_reason']")"
ops_field "$dispatch_answer" "all(x.get('courier', x.get('assigned_courier', '')).startswith('courier_') for x in d['rows'] if x['kind'] in ('offer', 'dispatch'))" | grep -qx True || fail "couriers are not pseudonyms: $dispatch_answer"
echo "  couriers are pseudonyms too"

echo
echo "4) there is no way to ask for it in clear:"
for args in '{"reveal":true}' '{"unmask":"customer"}' '{"fields":"customer_id"}' '{"columns":["customer_id"]}'; do
  full=$(python3 -I -c 'import json, sys; a = json.loads(sys.argv[1]); a["order_id"] = sys.argv[2]; print(json.dumps(a))' "$args" "$id")
  r=$(ops_call "$OPS_BASE" get_order "$caller" "$purpose" "$full")
  [[ "${r%% *}" == 400 ]] || fail "get_order with $args -> $r"
done
echo "  reveal, unmask, fields and columns arguments are refused (400)"
[[ $(curl -s -o /dev/null -w '%{http_code}' "$OPS_BASE/v1/orders/$id") == 404 ]] || fail "the gateway serves a raw order"
echo "  there is no raw order endpoint (404)"
denied() { local out; out=$(mysql_as "$1" "$2" "$3"); grep -qi 'denied' <<<"$out" || fail "$4 was not refused by the database: $out"; echo "  $4: refused by MySQL"; }
denied ops_reader "$OPS_READER_PASSWORD" "SELECT payload FROM recadia.outbox LIMIT 1" "reading an event's payload as the gateway's reader"
denied ops_reader "$OPS_READER_PASSWORD" "SELECT idempotency_key FROM recadia.orders LIMIT 1" "reading an idempotency key as the gateway's reader"
denied ops_reader "$OPS_READER_PASSWORD" "UPDATE recadia.orders SET state = 'delivered' WHERE id = '$id'" "writing an order as the gateway's reader"
denied ops_audit "$OPS_AUDIT_PASSWORD" "SELECT * FROM recadia_ops.audit_log LIMIT 1" "reading the audit log as the audit writer"
denied ops_audit "$OPS_AUDIT_PASSWORD" "UPDATE recadia_ops.audit_log SET caller = 'x'" "changing the audit log as the audit writer"
denied ops_audit "$OPS_AUDIT_PASSWORD" "DELETE FROM recadia_ops.audit_log" "deleting from the audit log as the audit writer"
[[ $(mysql_root_q "SELECT state FROM recadia.orders WHERE id = '$id'") == cancelled ]] || fail "the order changed"

echo
echo "5) a call without a caller, or without the issue or alert it acts for, is refused:"
for who in "|$purpose" "$caller|" "|" "$caller|because I said so" "$caller|issue:1 and my phone is 555-0100" "Bad Caller!|$purpose"; do
  c="${who%%|*}" p="${who#*|}"
  r=$(ops_call "$OPS_BASE" get_order "$c" "$p" "{\"order_id\":\"$id\"}")
  [[ "${r%% *}" == 403 ]] || fail "caller '$c' purpose '$p' -> $r"
  ! grep -q "shop-1" <<<"$r" || fail "a refused call answered with data: $r"
done
echo "  six calls with a missing or malformed caller or purpose: all 403, no data"
"$client" "$mcp" call get_order "{\"order_id\":\"$id\"}" >/dev/null 2>"$work/err" && fail "MCP answered without identity"
echo "  over MCP too: $(head -c 120 "$work/err")"

echo
echo "6) every call is written to the audit log, refused or not, with caller, purpose, operation, arguments and rows:"
before=$(mysql_root_q "SELECT COUNT(*) FROM recadia_ops.audit_log WHERE caller = '$caller' OR purpose = '$purpose'")
r=$(ops_call "$OPS_BASE" get_order "$caller" "$purpose" "{\"order_id\":\"$id\"}")
rows_ok=$(ops_field "${r#* }" "d['row_count']")
ops_call "$OPS_BASE" get_order "" "$purpose" "{\"order_id\":\"$id\"}" >/dev/null
ops_call "$OPS_BASE" get_order "$caller" "" "{\"order_id\":\"$id\"}" >/dev/null
ops_call "$OPS_BASE" run_sql "$caller" "$purpose" '{"q":"select 1"}' >/dev/null
ops_call "$OPS_BASE" get_order "$caller" "$purpose" '{"order_id":"no-such-order"}' >/dev/null
"$client" "$mcp" call get_dispatch_history "{\"caller\":\"$caller\",\"purpose\":\"$purpose\",\"order_id\":\"$seeded\"}" >/dev/null
after=$(mysql_root_q "SELECT COUNT(*) FROM recadia_ops.audit_log WHERE caller = '$caller' OR purpose = '$purpose'")
[[ $((after - before)) == 6 ]] || fail "6 calls added $((after - before)) audit rows"
echo "  6 calls (one answered, one without caller, one without purpose, one unknown operation, one unknown order, one over MCP): 6 audit rows"
audit=$(mysql_root_q "SELECT caller, purpose, operation, arguments, outcome, rows_returned FROM recadia_ops.audit_log WHERE caller = '$caller' OR purpose = '$purpose' ORDER BY id DESC LIMIT 6" | sort)
# expect <caller> <purpose> <operation> <arguments> <outcome> <rows>: one audit row, whole line.
expect() {
  local line
  line=$(printf '%s\t%s\t%s\t%s\t%s\t%s' "$@")
  grep -qxF -- "$line" <<<"$audit" || fail "no audit row: $line
$audit"
}
expect "$caller" "$purpose" get_order "{\"order_id\":\"$id\"}" ok "$rows_ok"
expect "" "$purpose" get_order "{\"order_id\":\"$id\"}" refused 0
expect "$caller" "" get_order "{\"order_id\":\"$id\"}" refused 0
expect "$caller" "$purpose" run_sql '{"q":"(invalid)"}' unknown_operation 0
expect "$caller" "$purpose" get_order '{"order_id":"no-such-order"}' not_found 0
expect "$caller" "$purpose" get_dispatch_history "{\"order_id\":\"$seeded\"}" ok 3
echo "  each row has who, why, what, with which arguments, how it ended and how many rows"
echo "  (the answered call returned $rows_ok rows and the row says $rows_ok)"
echo "  a name that looks like a name is kept even when unknown (run_sql above); arguments of an unknown operation are not"

echo "  the audit log is not a place to store free text: a value of the wrong shape, and a name of the wrong shape, are '(invalid)':"
ops_call "$OPS_BASE" get_order "$caller" "$purpose" '{"order_id":"call me on 555-0100"}' >/dev/null
ops_call "$OPS_BASE" run_sql2 "$caller" "$purpose" '{"q":"x"}' >/dev/null
ops_call "$OPS_BASE" list_orders_in_state_longer_than "$caller" "$purpose" '{"state":"call 555-0100","older_than":"soon"}' >/dev/null
ops_call "$OPS_BASE" get_order "$caller" "$purpose" '{"order_id":"'"$id"'","note 555-0100":"x"}' >/dev/null
shape=$(mysql_root_q "SELECT operation, arguments, outcome FROM recadia_ops.audit_log WHERE caller = '$caller' ORDER BY id DESC LIMIT 4" | sort)
want_row() {
  grep -qxF -- "$(printf '%s\t%s\t%s' "$@")" <<<"$shape" || fail "no audit row: $*
$shape"
}
want_row get_order '{"order_id":"(invalid)"}' invalid_arguments
want_row '(invalid)' '{"q":"(invalid)"}' unknown_operation
want_row list_orders_in_state_longer_than '{"older_than":"(invalid)","state":"(invalid)"}' invalid_arguments
want_row get_order "{\"(invalid)\":\"(invalid)\",\"order_id\":\"$id\"}" invalid_arguments
! grep -qF -- "555-0100" <<<"$shape" || fail "free text reached the audit log through an argument or a name"
echo "  four calls with free text in a value, an operation name, two values and an argument name: none of it recorded"

echo
echo "7) nothing in clear in the audit log or in the gateway's own logs:"
mysql_root_q "SELECT * FROM recadia_ops.audit_log" >"$work/audit_table" 2>&1
lite_compose logs --no-color ops-gateway >"$work/gateway_logs" 2>&1
for clear in "$customer" "$customer2" "$reason" "555-0100" "$courier_a" "$courier_b" "$lat" "$lng"; do
  for where in audit_table gateway_logs; do
    if grep -qF -- "$clear" "$work/$where"; then
      # Say where, and show the line with the text itself replaced so the evidence does not repeat it.
      line=$(grep -F -- "$clear" "$work/$where" | head -n 1)
      fail "'$clear' is in the $where: ${line//"$clear"/<THE TEXT>}"
    fi
  done
done
grep -q '"msg":"call"' "$work/gateway_logs" || fail "the gateway logs nothing about calls"
echo "  $(cat "$work/audit_table" "$work/gateway_logs" | wc -l | tr -d ' ') lines of audit log and logs checked"

echo
echo "8) a call that cannot be written down is not answered (the audit writer loses its right to insert):"
mysql_root_q "REVOKE INSERT ON recadia_ops.audit_log FROM 'ops_audit'@'%'" >/dev/null
r=$(ops_call "$OPS_BASE" get_order "$caller" "$purpose" "{\"order_id\":\"$id\"}")
restore_audit
[[ "${r%% *}" == 503 ]] || fail "with the audit log unwritable the call got: $r"
! grep -q "shop-1" <<<"$r" || fail "the call was answered although it could not be recorded: $r"
ops_field "${r#* }" "d['code']" | grep -qx audit_unavailable || fail "the refusal does not say why: $r"
echo "  503 audit_unavailable, no data"
r=$(ops_call "$OPS_BASE" get_order "$caller" "$purpose" "{\"order_id\":\"$id\"}")
[[ "${r%% *}" == 200 ]] || fail "after the right was given back the call got: $r"
echo "  and with the right given back it answers again"
