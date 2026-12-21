#!/usr/bin/env bash
# AC: the ops gateway answers three named operations (an order with its state history, orders stuck in a state, the dispatch history of an order) over HTTP and the same ones over MCP, there is no free query, every operation has a row limit and a time limit and a call over either is cut and says so, and the ADR and the agents doc say how an agent connects.
set -euo pipefail
source scripts/lib/lite-prometheus.sh
set -a; source "${ENV_FILE:-.env.example}"; set +a
source scripts/lib/ops-gateway.sh
mcp="$OPS_BASE/mcp"
client=scripts/lib/mcp_client.py
work=$(mktemp -d)
local_pid=""
cleanup() { [[ -n "$local_pid" ]] && kill "$local_pid" 2>/dev/null; [[ -n "${seeded:-}" ]] && forget_dispatch "$seeded"; rm -rf "$work"; }
trap cleanup EXIT
who=agent:evidence purpose=issue:85
fail() { echo "  $*"; exit 1; }

echo "1) make up starts the ops gateway, healthy, on the loopback only:"
ops_start_lite
lite_compose ps --format '{{.Service}} {{.Health}}' | grep -x 'ops-gateway healthy'
lite_compose port ops-gateway 8080 | grep -x "127.0.0.1:${OPS_GATEWAY_PORT:-8085}"
echo "  ops-gateway is healthy on 127.0.0.1:${OPS_GATEWAY_PORT:-8085}"

echo
echo "2) the catalog has the three operations, each with a row limit and a time limit:"
catalog=$(curl -sf "$OPS_BASE/v1/operations")
http_names=$(ops_field "$catalog" "' '.join(sorted(o['name'] for o in d['operations']))")
for op in get_order list_orders_in_state_longer_than get_dispatch_history; do
  grep -qw "$op" <<<"$http_names" || fail "operation $op is not in the catalog: $http_names"
done
ops_field "$catalog" "all(o['max_rows'] > 0 and o['time_limit'] not in ('', '0s') for o in d['operations'])" | grep -qx True ||
  fail "an operation has no row or time limit: $catalog"
echo "  $http_names"
ops_field "$catalog" "'; '.join(f\"{o['name']}: {o['max_rows']} rows, {o['time_limit']}\" for o in d['operations'])" | sed 's/^/  /'

echo
echo "3) there is no free query: no operation takes SQL, and an unknown operation or argument is refused:"
ops_field "$catalog" "any(p['name'] in ('sql', 'query', 'where', 'fields', 'columns') for o in d['operations'] for p in o['parameters'])" | grep -qx False ||
  fail "an operation takes a query-like parameter"
r=$(ops_call "$OPS_BASE" run_sql "$who" "$purpose" '{"query":"select * from orders"}')
[[ "${r%% *}" == 404 ]] || fail "run_sql -> $r"
echo "  run_sql -> 404"
r=$(ops_call "$OPS_BASE" get_order "$who" "$purpose" '{"order_id":"x","sql":"select 1"}')
[[ "${r%% *}" == 400 ]] || fail "get_order with an unknown argument -> $r"
echo "  get_order with an extra argument -> 400"
r=$(ops_call "$OPS_BASE" get_order "$who" "$purpose" "{\"order_id\":\"x' OR '1'='1\"}")
[[ "${r%% *}" == 400 ]] || fail "get_order with an injected id -> $r"
echo "  get_order with a quote in the id -> 400"

echo
echo "4) an order that went through placed, accepted and preparing: get_order returns it with its history:"
id=$(new_order "evidence-read-customer" 40.43217 -3.68123)
move_order "$id" accepted
move_order "$id" preparing
echo "  order $id"
sleep 2
r=$(ops_call "$OPS_BASE" get_order "$who" "$purpose" "{\"order_id\":\"$id\"}")
[[ "${r%% *}" == 200 ]] || fail "get_order -> $r"
body="${r#* }"
ops_field "$body" "d['rows'][0]['kind'] == 'order' and d['rows'][0]['order_id'] == '$id' and d['rows'][0]['state'] == 'preparing'" | grep -qx True || fail "the order row is wrong: $body"
ops_field "$body" "[x['state'] for x in d['rows'] if x['kind'] == 'state_change']" | grep -qx "\['placed', 'accepted', 'preparing'\]" || fail "the state history is wrong: $body"
echo "  state preparing, history: placed, accepted, preparing"
r=$(ops_call "$OPS_BASE" get_order "$who" "$purpose" '{"order_id":"no-such-order"}')
[[ "${r%% *}" == 404 ]] || fail "an unknown order -> $r"
echo "  an unknown order -> 404"

echo
echo "5) orders that have been in a state for longer than a given time:"
r=$(ops_call "$OPS_BASE" list_orders_in_state_longer_than "$who" "$purpose" '{"state":"preparing","older_than":"1s","city":"madrid"}')
[[ "${r%% *}" == 200 ]] || fail "list -> $r"
ops_field "${r#* }" "'$id' in [x['order_id'] for x in d['rows']]" | grep -qx True || fail "the order is not in the list: ${r#* }"
echo "  preparing for more than 1s: the order is listed"
r=$(ops_call "$OPS_BASE" list_orders_in_state_longer_than "$who" "$purpose" '{"state":"preparing","older_than":"1h"}')
ops_field "${r#* }" "'$id' in [x['order_id'] for x in d['rows']]" | grep -qx False || fail "a recent order is listed as stuck for an hour: ${r#* }"
echo "  preparing for more than 1h: the order is not listed"

echo
echo "6) the dispatch history of an order: when it was accepted, every offer, the assignment:"
seeded="ops-evidence-$RANDOM-$(date +%s)"
seed_dispatch "$seeded" courier-evidence-A courier-evidence-B
r=$(ops_call "$OPS_BASE" get_dispatch_history "$who" "$purpose" "{\"order_id\":\"$seeded\"}")
[[ "${r%% *}" == 200 ]] || fail "dispatch history -> $r"
body="${r#* }"
ops_field "$body" "d['rows'][0]['kind'] == 'dispatch' and 'assigned_courier' in d['rows'][0]" | grep -qx True || fail "no assignment: $body"
ops_field "$body" "[x['status'] for x in d['rows'] if x['kind'] == 'offer']" | grep -qx "\['rejected', 'accepted'\]" || fail "offers are wrong: $body"
echo "  assigned, with two offers in order: rejected, accepted"
for _ in $(seq 1 20); do
  r=$(ops_call "$OPS_BASE" get_dispatch_history "$who" "$purpose" "{\"order_id\":\"$id\"}")
  [[ "${r%% *}" == 200 ]] && break; sleep 1
done
[[ "${r%% *}" == 200 ]] || fail "dispatch never saw the real order $id: $r"
echo "  the real order is known to dispatch too"

echo
echo "7) a call over its row limit is cut, and says so (a gateway with the limit lowered to 2 rows):"
for i in 1 2 3; do new_order "evidence-read-customer-$i" 40.43217 -3.68123 >/dev/null; done
sleep 2
local_gateway 18085 "$work" OPS_MAX_ROWS=2
r=$(ops_call "http://127.0.0.1:18085" list_orders_in_state_longer_than "$who" "$purpose" '{"state":"placed","older_than":"1s"}')
body="${r#* }"
ops_field "$body" "len(d['rows']) == 2 and d['row_count'] == 2 and d['cut']['by'] == 'rows' and 'cut' in d['cut']['message']" | grep -qx True || fail "not cut at 2 rows: $body"
echo "  2 rows returned; cut: $(ops_field "$body" "d['cut']['message']")"
kill "$local_pid"; wait "$local_pid" 2>/dev/null || true; local_pid=""

echo
echo "8) a call over its time limit is cut, and says so (a gateway with the limit lowered to 1 nanosecond):"
local_gateway 18086 "$work" OPS_TIME_LIMIT=1ns
r=$(ops_call "http://127.0.0.1:18086" get_order "$who" "$purpose" "{\"order_id\":\"$id\"}")
body="${r#* }"
ops_field "$body" "d['cut']['by'] == 'time' and d['rows'] == [] and 'time limit' in d['cut']['message']" | grep -qx True || fail "not cut by time: $body"
echo "  no rows; cut: $(ops_field "$body" "d['cut']['message']")"
kill "$local_pid"; wait "$local_pid" 2>/dev/null || true; local_pid=""
echo "  a limit can only be lowered: the same variables above the operation's own limit change nothing"
local_gateway 18087 "$work" OPS_MAX_ROWS=100000 OPS_TIME_LIMIT=1h
ops_field "$(curl -sf http://127.0.0.1:18087/v1/operations)" "[o['max_rows'] for o in d['operations']]" | grep -qxF "$(ops_field "$catalog" "[o['max_rows'] for o in d['operations']]")" || fail "a cap above the limit loosened it"
kill "$local_pid"; wait "$local_pid" 2>/dev/null || true; local_pid=""

echo
echo "9) the same catalog is served as MCP: a client lists exactly the HTTP operations and calls them:"
mcp_names=$("$client" "$mcp" tools | sort | tr '\n' ' ' | sed 's/ $//')
[[ "$mcp_names" == "$http_names" ]] || fail "MCP lists '$mcp_names', HTTP lists '$http_names'"
echo "  MCP lists: $mcp_names"
out=$("$client" "$mcp" call get_order "{\"caller\":\"$who\",\"purpose\":\"$purpose\",\"order_id\":\"$id\"}")
ops_field "$out" "d['rows'][0]['order_id'] == '$id' and len(d['rows']) == 4" | grep -qx True || fail "MCP get_order answered: $out"
echo "  get_order over MCP: the order and its three state changes"
out=$("$client" "$mcp" call list_orders_in_state_longer_than "{\"caller\":\"$who\",\"purpose\":\"$purpose\",\"state\":\"preparing\",\"older_than\":\"1s\"}")
ops_field "$out" "'$id' in [x['order_id'] for x in d['rows']]" | grep -qx True || fail "MCP list answered: $out"
echo "  list over MCP: the order is listed"
"$client" "$mcp" call get_order "{\"order_id\":\"$id\"}" >/dev/null 2>"$work/err" && fail "MCP answered without a caller"
grep -q caller "$work/err" || fail "the refusal does not say what is missing: $(cat "$work/err")"
echo "  without a caller: refused ($(head -c 100 "$work/err"))"

echo
echo "10) the ADR records the design and the agents doc says how an agent connects:"
adr=$(ls docs/adr/*-ops-gateway*.md)
grep -q "$(basename "$adr")" docs/adr/README.md || fail "$adr is not in docs/adr/README.md"
for word in "read-only" "MCP" "audit" "masked" "ops_reader"; do grep -qi "$word" "$adr" || fail "$adr does not mention $word"; done
grep -q "http://127.0.0.1:8085/mcp" docs/playbook/agents.md || fail "docs/playbook/agents.md does not give the gateway's address"
grep -q "claude mcp add" docs/playbook/agents.md || fail "docs/playbook/agents.md has no command to connect"
echo "  $(basename "$adr") records the design; docs/playbook/agents.md gives the address and the command"
