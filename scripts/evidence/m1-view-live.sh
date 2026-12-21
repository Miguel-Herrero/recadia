#!/usr/bin/env bash
# AC: during a city-sim run the page shows courier dots moving, orders appearing at shops, a line when a courier is assigned and the order removed when it is delivered, with the tile provider's attribution visible (headless browser screenshot plus counts of streamed events by type).
set -euo pipefail
export GOWORK=off
source scripts/lib/lite-prometheus.sh
set -a; source "${ENV_FILE:-.env.example}"; set +a

# The browser: Playwright's image only for the Chromium in it, pinned by digest (multi-arch).
browser_image='mcr.microsoft.com/playwright:v1.49.0-noble@sha256:0fc07c73230cb7c376a528d7ffc83c4bdcdcd3fc7efbe54a2eed72b1ec118377'
out=".evidence/m1-view-live"
name="recadia-view-browser-$$"
rm -rf "$out"; mkdir -p "$out"
work="$(mktemp -d)"
cleanup() { docker rm -f "$name" >/dev/null 2>&1 || true; rm -rf "$work"; }
trap cleanup EXIT

json() { python3 -c 'import json,sys; d=json.load(sys.stdin)
for k in sys.argv[1].split("."): d=d[k]
print(d)' "$1"; }

echo "0) no order of an earlier run is still being dispatched:"
make --no-print-directory up >"$work/up.txt" 2>&1 || { tail -20 "$work/up.txt"; echo "  make up failed"; exit 1; }
require_quiet_dispatch
echo "  none"

echo
echo "1) city-view is up, and its page and stream answer on the loopback only:"
view="http://127.0.0.1:${CITY_VIEW_HTTP_PORT:-8084}"
curl -sf "$view/readyz" >/dev/null || { echo "  city-view is not ready"; exit 1; }
curl -sf "$view/" | grep -q 'maplibre-gl' || { echo "  the page does not load the map library"; exit 1; }
echo "  $view/ and /readyz answer"

echo
echo "2) a headless browser opens the page on the lite network, before the scenario starts:"
net=$(docker inspect "$(lite_compose ps -q city-view)" --format '{{range $k, $v := .NetworkSettings.Networks}}{{$k}}{{end}}')
docker run -d --name "$name" --network "$net" --ipc=host \
  -v "$PWD/scripts/lib:/lib-view:ro" -v "$PWD/$out:/out" "$browser_image" \
  node /lib-view/view-browser.mjs http://city-view:8080/ /out 600 >/dev/null
for _ in $(seq 1 60); do [[ -f "$out/ready" ]] && break; sleep 1; done
[[ -f "$out/ready" ]] || { echo "  the page never connected to the stream:"; docker logs "$name" 2>&1 | tail -20; exit 1; }
echo "  connected"

echo
echo "3) the simulator plays evening-smoke (about 3 minutes) while the browser watches; the stack was brought up in step 0 and nothing restarts it now (make sim would run make up again):"
scripts/sim.sh evening-smoke | tee "$work/sim.txt"
summary=$(sed -n 's/^SUMMARY //p' "$work/sim.txt")
[[ -n "$summary" ]] || { echo "  the run printed no summary"; exit 1; }
placed=$(json orders.placed <<<"$summary")
delivered=$(json orders.delivered <<<"$summary")
echo "  the simulator placed $placed orders and delivered $delivered"
sleep 6 # the last events reach the page
touch "$out/stop"
docker wait "$name" >/dev/null
[[ -f "$out/result.json" ]] || { echo "  the browser wrote no result:"; docker logs "$name" 2>&1 | tail -20; exit 1; }

echo
echo "4) what the page showed, by its own counters (events streamed to it, by type):"
service_side() {
  echo
  echo "  the service's side of it (log and counters):"
  lite_compose logs --no-color --tail 25 city-view 2>&1 | sed 's/^/  /' || true
  for m in city_view_clients_dropped_total city_view_events_malformed_total city_view_events_received_total; do
    printf '  %s ' "$m"
    lite_compose exec -T lgtm curl -sfG --data-urlencode "query=sum($m)" http://127.0.0.1:9090/api/v1/query 2>&1 |
      python3 -c 'import json,sys; r=json.load(sys.stdin)["data"]["result"]; print(r[0]["value"][1] if r else "none")' 2>&1 || echo "unavailable"
  done
  exit 1
}
python3 - "$out/result.json" "$placed" "$delivered" <<'EOF' || service_side
import json, sys
r = json.load(open(sys.argv[1]))
placed, delivered = int(sys.argv[2]), int(sys.argv[3])
last, page = r["last"], r["page"]
c = last["counts"]
for k in sorted(c): print(f"  {k:14s} {c[k]}")
peak = {k: max(s["drawn"][k] for s in r["samples"]) for k in ("couriers", "orders", "lines")}
print(f"  moved          {last['moves']} position updates changed where a courier is")
print(f"  peak drawn     {peak}")
print(f"  reconnections  {last['snapshots'] - 1}")
print(f"  orders         {last['appeared']} appeared ({last['opened']} by an event), {last['removed']} removed ({last['closed']} by an event)")

def diagnose():
    print("  why, by the browser's own account:")
    print(f"  stream: {last.get('sseState')} (errors seen {last.get('errors')}), status text {page.get('status')!r}")
    print(f"  map: library loaded {page.get('maplibreLoaded')}, WebGL {page.get('webgl')}, canvas {page['canvas']}, ready {last.get('mapReady')}, last map error {last.get('mapError')!r}")
    print(f"  tile requests {r['tileRequests']}")
    for p in r.get("problems", []): print("   ", p)
    if not r.get("problems"): print("    (no console error, exception or failed request)")
    print("  samples (seconds in, stream, map, counts):")
    t0 = r["samples"][0]["at"] if r["samples"] else 0
    for s in r["samples"][:: max(1, len(r["samples"]) // 12)]:
        print(f"    {(s['at'] - t0) // 1000:4d}s sse={s.get('sseState')} map={s['mapReady']} counts={s['counts']}")

def need(ok, what):
    if not ok:
        print("  FAIL:", what); diagnose(); sys.exit(1)

need(last["connected"] and last["mapReady"], "the page was not live with a map at the end")
need(c.get("config", 0) >= 1 and c.get("snapshot", 0) >= 1, "no map settings or snapshot was streamed")
need(last["moves"] >= 50, f"courier dots hardly moved ({last['moves']} position updates)")
need(peak["couriers"] >= 5, f"only {peak['couriers']} courier dots at the most")
need(last["appeared"] >= 0.9 * placed, f"{last['appeared']} orders appeared for {placed} placed ({last['opened']} by an event, the rest in a snapshot after a reconnect)")
need(peak["orders"] >= 1, "no order was ever drawn")
need(last["assigned"] >= 0.9 * placed, f"{last['assigned']} assignments for {placed} orders")
need(last["maxLines"] >= 1 and peak["lines"] >= 1, "no line was ever drawn between a courier and an order")
need(last["removed"] >= 0.9 * delivered, f"{last['removed']} orders removed for {delivered} delivered ({last['closed']} by an event)")
need(page["canvas"], "the map has no canvas")
print("  the dots moved, orders appeared, lines were drawn, delivered orders were removed")

print()
print("5) the tile provider's usage policy: attribution on the map, and the page's origin sent as Referer:")
print("  attribution on the map:", repr(page["attribution"]))
need(page["attribution"] and "OpenStreetMap" in page["attribution"], "the OpenStreetMap attribution is not shown")
need(page["attributionVisible"], "the attribution is collapsed behind a button")
print(f"  {r['tileRequests']} tile requests, e.g.:")
for t in r["tiles"]: print("   ", t["url"], "Referer:", t["referer"])
need(r["tileRequests"] >= 1, "the page asked for no tiles")
need(all(t["referer"] for t in r["tiles"]), "a tile request carried no Referer")
need(all(t["url"].startswith("https://tile.openstreetmap.org/") for t in r["tiles"]), "tiles do not come from the provider the policy is kept for")
print(f"  last peak: {r['best']['drawn']}")
EOF

echo
echo "6) the screenshot is of a map, not a blank page:"
png="$out/m1-view-live.png"
[[ -f "$png" ]] || { echo "  no screenshot"; exit 1; }
size=$(wc -c <"$png" | tr -d ' ')
head -c 8 "$png" | od -An -c | grep -q 'P   N   G' || { echo "  not a PNG"; exit 1; }
[[ "$size" -gt 20000 ]] || { echo "  the screenshot is only $size bytes: a blank page"; exit 1; }
echo "  $png ($size bytes)"

echo
echo "7) the lite Prometheus counted the same events (streamed to the browser; changes decided; events read off the bus):"
sleep 12 # the metrics are exported every 5 s
prom_by_kind() {
  lite_compose exec -T lgtm curl -sfG --data-urlencode "query=sum by (kind) ($1)" http://127.0.0.1:9090/api/v1/query |
    python3 -c 'import json,sys
for r in sorted(json.load(sys.stdin)["data"]["result"], key=lambda r: r["metric"]["kind"]): print("  %-14s %d" % (r["metric"]["kind"], int(float(r["value"][1]))))'
}
for m in city_view_events_received_total city_view_changes_total city_view_events_streamed_total; do
  echo "  $m"; prom_by_kind "$m" | sed 's/^/  /'
done
streamed_positions=$(lite_compose exec -T lgtm curl -sfG --data-urlencode 'query=sum(city_view_events_streamed_total{kind="position"})' http://127.0.0.1:9090/api/v1/query | python3 -c 'import json,sys; print(int(float(json.load(sys.stdin)["data"]["result"][0]["value"][1])))')
page_positions=$(json last.counts.position <"$out/result.json")
[[ "$streamed_positions" -ge "$page_positions" ]] || { echo "  the page counted more positions ($page_positions) than were streamed ($streamed_positions)"; exit 1; }
echo "  positions: the page counted $page_positions, the service streamed $streamed_positions to all browsers it ever had"
