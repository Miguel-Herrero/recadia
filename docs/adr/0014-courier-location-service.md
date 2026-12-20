# 0014. The courier-location service: latest position in Redis, HTTP batches, short-lived events

**Context.** Dispatch has to offer an order to the nearest courier, so it needs to know where
couriers are *now*. A position is personal data: where a person was at a given moment must not be
kept longer than needed. The service takes a position every 4 seconds from each courier (about 112 a
second at the simulated scale) and has to answer within seconds, and forget.

**Decision.**

- **Transport: HTTP batches, not a gRPC stream.** A phone on a mobile network drops and
  reconnects all the time. A batch is one request that either succeeded or can be sent again
  (a position that is not newer than the stored one changes nothing), so there is no session to
  resume and a phone can send the positions it collected while offline. A stream needs an open
  connection per courier (450 now, thousands later) and a protobuf contract in a registry that M1
  does not have yet. At this rate the cost of a request per batch is negligible. The nearby query is
  a `POST` so that coordinates do not appear in URLs, which proxies, access logs and traces record.
- **Storage: Redis, the cache instance, no database.** A Redis geo index answers "within a radius,
  nearest first" without any geographic index of ours, and a sorted set beside it holds when each
  position was recorded. One script changes both, and one script queries and filters them, so they
  cannot disagree. Positions are in the *cache* Redis, which does not persist and may evict: that is
  acceptable and wanted here, because a lost position is replaced by the next one within seconds,
  and a persisted position is a retention problem. MySQL would add writes of 112 rows a second that
  must then be deleted.
- **Newest wins by the phone's clock; visibility and deletion by the service's.** `recorded_at`
  decides only which of two positions is newer: one that is not strictly newer than the stored one
  changes nothing, so retries, reordering and a phone that sends its backlog late cannot move a
  courier backwards. When the service received a position decides freshness (under 30 s counts) and
  deletion, kept in a second sorted set, so a phone whose clock runs behind (issue #48) stays
  visible while it reports. A phone more than 5 s ahead of the service is rejected, so a wrong clock
  cannot pin a courier's position as "newest" for hours. A wrong clock is visible in
  `courier_location_position_age_seconds`.
- **Disappears after 30 s, deleted within an hour.** Freshness is a filter at query time, so it is
  exact. Deletion is a sweeper every minute that removes positions received more than 30 minutes ago
  from all three indexes. The service refuses to start when retention plus the sweep interval exceeds one
  hour, so the limit is configuration that cannot be set wrong.
- **Events: best effort, short-lived, in memory.** Every position that becomes a courier's latest is
  published for the live city view (`courier-location.position.recorded.v1`). This is a deliberate
  deviation from the *outbox* rule of the principles: an outbox row per position would put 112
  personal-data writes a second in MySQL to protect an event whose successor arrives 4 seconds
  later. Instead publishing goes through a bounded queue and never blocks a request; a full queue or
  a failed publish drops the event and counts it. The stream holds events in memory for 30 minutes,
  so the bus is not a longer-lived copy of the data than the store. Consumers must treat events as
  "latest known position", not as a complete history; route history is out of scope.
- **Latitude is limited to ±85.05°**, the range of the geographic index. Couriers do not ride there,
  and rejecting it keeps invalid input from reaching Redis.

**Consequences.**

- A Redis restart or eviction forgets positions; couriers reappear within one reporting interval.
  Nearest-courier queries are briefly incomplete then. The queue Redis is unaffected.
- Nearby filters freshness inside the script after the radius search, so a query costs a little per
  stale courier still inside the radius (at most one hour's worth). At 450 couriers this is
  immaterial; a much larger fleet should sweep stale couriers out of the geo index sooner.
- There is no authentication or ownership check on either endpoint: courier login is E8, and callers
  are internal services and the simulator. Anyone who can reach the service can read every courier's
  position and write any courier's position, so it must stay on the internal network until E8.
- Erasure on request: positions expire on their own within an hour; an erasure request needs no
  separate path in the store or the stream. That is an argument made here, not yet tested end to end.
