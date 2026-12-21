# 0017. The city-view service: the city on a map, from the events alone

**Context.** Whether the city is working can only be read from graphs today. On a map, an order that
waits too long at a shop and a courier who stopped moving are visible at a glance, and anyone
being shown the project can see what it does without reading a dashboard.

**Decision.**

- **A service of its own, with no database.** `city-view` subscribes to the order events
  (`orders.order.<state>.v1`), the position events (`courier-location.position.recorded.v1`) and
  the assignment events (`dispatch.order.assigned.v1`), folds them into a picture of the city held
  in memory, and streams it to a page. It never calls another service and never reads a database;
  `m1-view-no-db` checks that no database driver is even linked in.
- **Server-Sent Events, nothing else.** `GET /events` sends the map settings (`config`), then the
  whole state (`snapshot`), then one event per change: `position`, `courier_gone`,
  `order_opened`, `order_updated`, `assigned`, `order_closed`. The page makes no other request for
  data, and a test fails if its script uses `fetch`, `XMLHttpRequest` or a web socket.
  A one-way stream is all a view needs, the browser reconnects by itself (after 1 s, as the server
  asks), and every reconnect starts with the state, so there is no resume protocol to get wrong.
- **A browser never sees an empty map.** The state is in memory, so a connection is answered
  with the snapshot at once. After a restart of the service the state is rebuilt from the bus's own
  history (orders and assignments from the last 6 hours, positions from the last 2 minutes, read
  with ordered consumers that leave nothing behind on the server) and readiness waits for that,
  up to 30 s, so that the first browser after a restart does not see a half-drawn city either.
- **Positions are coalesced per courier.** A phone reports every few seconds, and many couriers
  at simulated scale multiplied by every browser would not keep up. The view always keeps the
  latest position of each courier, and tells browsers about it at most once a second per courier;
  what a throttled courier would have sent is held and sent, latest only, when the second is over.
  A browser that falls 512 changes behind is cut off, not waited for: it reconnects and gets the
  state again.
- **Late and repeated events change nothing.** An order never moves back to an earlier state, an
  ended order is not reopened by a late event, a position older than the held one is dropped, and an
  assignment that arrives before its order is kept until the order does. The consumers
  are idempotent by construction, so there is nothing to deduplicate and nothing to dead-letter:
  an event that cannot be read is counted (`city_view_events_malformed_total`) and skipped.
- **Personal data.** Couriers appear under the pseudonymous id the platform uses, with no name. The
  customer is never identified, and the place of delivery is sent to the page only once a courier
  has the order. Positions and addresses live in memory only and are never logged.
  The page has no login and is published on `127.0.0.1` only, which is the whole access control.
- **Map and tiles.** MapLibre GL draws raster tiles. The default provider is OpenStreetMap's own
  tile server (`TILE_URL`), whose [usage policy](https://operations.osmfoundation.org/policies/tiles/)
  is kept as follows: the attribution is a part of the map and always visible (`TILE_ATTRIBUTION`,
  sent with the settings and checked by `m1-view-live`); the page's origin goes to the provider as
  the `Referer` (`Referrer-Policy: strict-origin-when-cross-origin`); tiles are fetched by the
  browser on demand and never in bulk, and no deeper than zoom 19; nothing is prefetched or cached
  by the service. That policy is for light use: a deployment that is not a laptop must set
  `TILE_URL` to a provider it has an agreement with.
- **Dependencies.** Nothing new on the Go side (NATS client, OpenTelemetry). MapLibre GL JS is loaded
  by the page from a CDN at a fixed version, so that no JavaScript toolchain enters the repository; the
  browser needs the internet for tiles anyway.

**Consequences.**

- The view is as good as the bus: if dispatch or courier-location is down, orders still appear but
  nobody is assigned, and the map says so by showing it.
- Memory grows with the open orders and the couriers on the map, not with history. A courier who
  reports nothing for 2 minutes leaves the map; an order that never ends stays, on purpose: that
  is a stuck order.
- Position events are kept by the bus for 30 minutes at most, so a restart after a longer outage
  shows couriers again only as they report.
- MapLibre is not pinned by hash (no subresource integrity) and not vendored: it is a third-party
  script served by a CDN. Vendoring it with a lockfile, or adding the hash, is the next step
  and wants a machine that can fetch it.
- No metric tells how old the newest event the view has read is, so a bus that stalls silently is
  not alerted on yet; `ServiceDown` covers the process, and `city_view_events_received_total`
  not moving during a scenario shows the rest.
- The page's layout and its Content-Security-Policy are checked only by the one screenshot of
  `m1-view-live` and by the headers a test asserts; no test renders other viewport sizes or
  checks that the page works under a stricter policy. A page that is slightly off is not a
  failure of any acceptance criterion.
- `m1-view-live` needs a Chromium image and a browser with WebGL (software rendering is enough)
  and internet access for tiles, and takes minutes. On a slow runner it has failed once with the
  stream silent after the first two events; the evidence now prints the browser's console, the
  stream's state and the service's log when that happens, and the page opens a new stream when the
  browser gives up on the old one. The cause of that one failure is not established.
