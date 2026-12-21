# 0023. Outbox events are published in the order they were saved

**Context.** The template's outbox published pending events `ORDER BY occurred_at, id`. `occurred_at`
is the clock of the replica that wrote the row and `id` is a random UUID, so two events of one
aggregate saved by replicas whose clocks disagree could be announced in the wrong order. `orders` and
`dispatch` inherited this (issue #52).

**Decision.**

- `outbox` gets `seq bigint NOT NULL AUTO_INCREMENT` (unique), and the relay reads `ORDER BY seq`.
  The pending index becomes `(published_at, seq)`. One migration per module: the template, `orders`
  and `dispatch`. New services get it from the template.
- Chosen over the alternatives: a per-aggregate version column (needs every writer to carry the
  version, a bigger change to each domain); a database-side timestamp (`NOW(6)` is still a clock, and
  ties are possible). A sequence the database hands out needs no clock and no change in the domain.
- `occurred_at` stays in the row and in the event: it says when the thing happened, and the
  oldest-entry alerts still read it. It just no longer decides the order.

**Consequences.**

- Events of one aggregate are published in the order their inserts ran. Writers of one aggregate
  already serialise on the aggregate's row lock, so the insert order is the commit order for them.
- Known limit: InnoDB hands out `seq` at insert, not at commit. Two transactions on *different*
  aggregates can commit out of `seq` order, so across aggregates the order is approximate. That is out
  of scope of #52, and consumers never relied on it.
- Known limit: with several relays, `SKIP LOCKED` lets one relay take a later event of an aggregate
  while another still holds an earlier one in flight. Unchanged by this decision; ordering of one
  aggregate is guaranteed with one relay at a time, and not yet with several.
- The migration numbers rows already present in primary key (UUID) order. Only pending rows matter
  and the outbox is normally nearly empty, but events pending during the migration may be published in
  an arbitrary order once.
- Gaps in `seq` (rolled back inserts) are harmless: only the order is used.
