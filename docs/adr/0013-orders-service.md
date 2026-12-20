# 0013. The orders service: forward-only states, one lock per order, events from an outbox

**Context.** Dispatch, tracking and (later) billing all depend on what state an order is in. If an
order could step backwards, or the company heard about a change twice or never, a courier could be
sent for a cancelled order or a customer charged twice. The service has to make those cases
impossible, not just unlikely. The [service template](0011-service-template-and-migration-lint.md)
already provides the outbox and the publisher.

**Decision.**

- **Life of an order:** `placed → accepted → preparing → picked_up → delivered`, and `cancelled`
  from any state before `delivered`. The rule lives in one place, `domain.State.CanMoveTo`, and a
  test checks all 36 pairs of states against a table written separately. The only way to a state is
  `Order.Transition`; a rejected move returns the order unchanged and the API answers `409`.
- **Concurrency by lock, not by version.** A transition runs inside one MySQL transaction that
  reads the order with `SELECT … FOR UPDATE`, decides, writes and records the event. Concurrent
  requests queue on the row, so each decides on the state the previous one left. With an optimistic
  version check, "accepted" racing "cancelled" would reject "cancelled" even though it is legal
  after "accepted"; the issue asks for both to succeed in turn.
- **Announce once = outbox + deduplication.** The event is written in the same transaction as the
  change, so it exists if and only if the change does. The relay publishes it with the event id as
  the JetStream message id; the stream remembers ids for 24 hours (`natsbus.DuplicateWindow`). A
  process that dies after publishing and before marking publishes again on restart and the bus drops
  the copy. This is exactly once *inside that window*: a relay that stays down for more than 24
  hours between publishing and marking could duplicate, and consumers must still deduplicate by
  event id, as the principles require.
- **Event types** are `orders.order.<state>.v1`, and the type is the NATS subject, on one stream
  (`ORDERS`, subjects `orders.>`). Placing an order publishes `orders.order.placed.v1`. The payload
  is JSON, as in the template; Protobuf with Buf is not part of M1. A cancellation carries `reason`
  and `with_cost`; cancelling after pickup requires a reason and sets `with_cost`.
- **Idempotent placement.** `POST /v1/orders` requires an `Idempotency-Key`. It is a unique column;
  a second request with the same key, even concurrent, gets the stored order (`200` instead of
  `201`) and stores and announces nothing. The replay is compared with the first request (shop,
  customer, city, pickup, dropoff, after trimming): a different one gets `422` naming the conflict,
  and stores nothing. The comparison reads the stored order's fields, so it needs no extra column
  and covers orders created before it existed.
- **What the service does not have.** No task queue, no Redis and no outbound provider: the template
  parts that existed only for the `Item` example were removed rather than left as dead code. There
  is no event consumer yet; the first service that needs one copies it from the template.
- **No ownership check on reads (yet).** Customer login is out of scope for M1, shop and customer
  ids are opaque, and in M1 the simulator plays shop and courier through the same API. Order ids are
  random UUIDs. The ownership check the Definition of Done asks for arrives with the first
  authenticated caller.

**Consequences.**

- `POST /v1/orders/{id}/transitions` serialises on the order, so a hot order is a hot row. Orders
  see a handful of transitions in their life, so this is cheap.
- Events of one order keep their order because transitions of one order are serialised and the
  relay publishes by `occurred_at`; several relays running at once could still reorder events of one
  order across batches, which consumers must tolerate (they have the state in the payload).
- Personal data (customer reference, drop-off location, cancel reason) is annotated in the
  migration comments and sits in the outbox payload too; erasure has to cover both.
