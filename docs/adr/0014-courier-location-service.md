# 0014. Courier location: latest position only, in Valkey, ordered by the phone and aged by the server

**Context.** Dispatch has to offer an order to the nearest courier, so it needs where couriers are
now. Phones report every few seconds (450 couriers at simulated scale, about 112 positions a
second). Where a person was at a given moment is personal data and must not be kept longer than it
is needed. Positions arrive late and out of order over mobile networks.

**Decision.**

- **Only the latest position per courier, in Valkey** (the lite profile's cache instance). A geo
  set answers "who is within r metres, nearest first" with `GEOSEARCH`; two sorted sets keep each
  courier's sent time and received time. No MySQL and no history: route history is out of scope,
  and a store that keeps only the latest position cannot leak a route.
- **Two clocks, one job each.** The phone's time (`at`) orders positions: a Lua script stores a
  position only if it was sent later than the stored one, so a late or retried position never
  replaces a newer one, and two positions of one courier cannot interleave. The server's receive
  time decides freshness (visible for 30 s) and retention (deleted after an hour), so a phone with a
  wrong clock can neither keep itself visible nor expire early. A timestamp more than a minute in
  the future is refused.
- **Freshness is filtered at query time**, after a geo search that is unbounded inside the radius,
  so stale couriers never take the places of fresh ones in the limit.
- **Retention by a janitor**, every minute, deleting from all three sets everyone received more than
  59 minutes ago, so nothing is older than an hour. The event stream (`LOCATIONS`) has the same max
  age, because events carry positions too.
- **HTTP batches, not a gRPC stream.** `POST /v1/positions` takes a batch of up to 500, which is
  what phones send after a gap, and is trivial to load-test; one request per position at 112 a
  second costs nothing worth a stream. A batch with any invalid position is refused whole (`400`),
  so a client bug is seen rather than half applied.
- **Events are best effort.** Every stored position is published as
  `locations.courier.position_reported.v1` on JetStream for the live city view. A publish failure is
  logged and the request still succeeds: the stored position is the truth, and the next one, seconds
  later, supersedes a lost event. There is no outbox: positions are superseded, not accumulated.
- **Nothing positional in logs.** The access log has the route pattern, never the URL or body;
  validation errors never echo coordinates.

**Consequences.**

- Valkey's cache instance evicts under memory pressure (`allkeys-lru`): an evicted set loses every
  position, and couriers reappear with their next report, within seconds. At 450 couriers the sets
  are a few hundred kilobytes.
- A query is a geo search plus one pipelined read of the two time sets; it is O(couriers in the
  radius), fine for a city. A much larger fleet would shard the geo set by city.
- Positions are not authenticated: courier login (E8) is out of scope. Until then any caller can
  report a position for any courier id.
