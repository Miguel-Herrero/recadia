# 0015. The dispatch service: offers one courier at a time, the database keeps the rules

**Context.** Once a shop accepts an order, a courier must be asked within 30 seconds (99% of orders).
A courier who says no, or does not answer, makes way for the next one; nobody is asked twice about the
same order, and nobody holds two orders at once, even when many orders and few couriers meet at the
same moment. The service must also say, from outside, how long orders wait.

**Decision.**

- **Input: the `orders.order.*.v1` events, one durable consumer.** `accepted` starts dispatch;
  `delivered` and `cancelled` end it (an open offer is withdrawn, the courier is free); other states are
  acknowledged and ignored. One consumer for all three keeps their order. The 30 seconds count from the
  event's `occurred_at`, the moment the shop accepted, so lateness in `orders` or the bus shows up in
  the SLO and is not hidden. A consumer that does not exist yet starts at the beginning of the stream, so
  a dispatch deployed late replays the history in order: orders since delivered or cancelled end up
  closed and only orders still open are offered.
- **Idempotent twice over.** The event id is recorded with the change in one transaction, and the order
  id is the primary key of `dispatch_orders`, so a redelivery, or the same order under another event id,
  starts nothing. A `cancelled`/`delivered` that arrives before its `accepted` leaves a closed order
  behind, so the late `accepted` starts nothing either.
- **One offer at a time, sequential, nearest first.** The loop asks `courier-location` for couriers near
  the pickup (fresh positions only, nearest first, 3 km, 50 at most), skips those already asked or busy,
  and offers to the first that works. The offer lives `OFFER_TTL` (20 s); on rejection or expiry the
  order returns to waiting and is tried again immediately. When nobody is left to ask the order waits
  and is searched again every 2 seconds, so a courier who comes online is found. The alternative,
  offering to several couriers at once, makes assignment a race and is out of scope.
- **The rules are constraints, not code.** `courier_holds` has the courier as its primary key and holds
  one row per open offer or assignment: a second insert for the same courier fails, whatever the
  number of dispatch replicas. `offers` is unique per (order, courier), which is "never asked twice".
  Every transaction takes the order's row lock first (a fixed lock order), and a deadlock between index
  locks is retried. Replicas claim due orders with `FOR UPDATE SKIP LOCKED` and a short lease, so none
  works on the same order, and a replica that dies leaves its orders to return after the lease.
- **MySQL, not Redis.** The state is transactional and must survive restarts; MySQL also gives the
  outbox. Positions stay in `courier-location`, which is critical here: when it fails the order stays
  waiting and the client's retries are bounded by a budget (ADR 0014 explains why positions are cache).
- **Events from an outbox.** `dispatch.offer.created.v1` (how a courier's app learns of an offer, and
  until it does the courier cannot answer) and `dispatch.order.assigned.v1` (announces the assignment)
  go out through the outbox, like those of `orders`, onto the `DISPATCH` stream.
- **The courier answers over HTTP:** `POST /v1/offers/{id}/response` with `courier_id` and
  `accept`/`reject`. An offer made to another courier is a 404, the same as an unknown one; an offer
  no longer open (answered, expired, withdrawn) is a 409.
- **Measured at the source of truth.** The SLO is a counter, `dispatch_first_offer_total{result}`,
  counted once per order: `within` or `late` when the first offer is made, and `late` at 30 s for an
  order that has no offer yet, so an order with no courier spends budget while it waits and is not
  invisible. The unassigned-order age is a gauge per city computed from MySQL at each scrape; a city that
  emptied reports 0 so its alert resolves. If MySQL cannot be read nothing is reported, so the series
  goes stale instead of looking healthy.

**Consequences.**

- Not scored beyond distance, no batching, no pricing: out of scope, as the issue says. Distance is as the
  crow flies, as `courier-location` reports it.
- An order whose every nearby courier was asked stays waiting for newcomers and is not escalated by
  dispatch; the unassigned alert (10 minutes) is what brings a person in.
- Each waiting order costs one `courier-location` call every 2 seconds. At 450 couriers this is
  immaterial; a much larger backlog needs a cache of nearby couriers per area or a push.
- Waiting orders are taken oldest first, 50 per tick, each postponed by 2 seconds. A backlog of more than
  about 200 orders that nobody can take (a city with no couriers during a long outage) would crowd out
  newer orders that could be served, and they would be late. Not handled: a longer postponement for
  orders that found nobody, or a claim per city, is the fix when it is seen.
- A restart loses nothing; a crash between committing an offer and counting the metric loses one count
  of the SLO. Accepted: the SLO is a ratio over thousands of orders.
- There is no courier authentication yet (E8): `courier_id` in the response is a claim. The service must stay
  on the internal network until then; the check only keeps one courier from answering another's offer by
  mistake.
- Offers are not retained: rows are never deleted yet. Retention and erasure of dispatch history
  (couriers' pseudonymous references) are not covered; this is recorded as a known limit in
  `services/dispatch/README.md`. The personal fields are declared next to the schema, but the logs
  carry `courier_id` without redaction: the template has no redacting logger yet.
