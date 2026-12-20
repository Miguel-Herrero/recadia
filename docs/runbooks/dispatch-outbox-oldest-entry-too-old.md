# Dispatch outbox: oldest entry too old

**Alert:** `DispatchOutboxOldestEntryTooOld` · **Severity:** page · **Owner:** the team that owns `dispatch` (Logistics)

## What it means

Dispatch saves every offer it makes and every assignment, then announces them from a table (the
outbox). For at least four minutes the oldest waiting entry was over two minutes old, so announcing has
stopped. Dispatch still chooses couriers, but nobody is told: a courier's app never receives its
offer, so offers expire unanswered and orders are passed from courier to courier without anyone
accepting. Assignments are not announced either, so the rest of the company does not learn that an
order has a courier.

## Is it real?

1. In Grafana Explore:

    ```promql
    dispatch_outbox_oldest_pending_age_seconds{job="dispatch"}
    ```

    A line climbing steadily is real; one that returns to 0 is a stall that recovered. The Service RED
    dashboard shows the same in its **Outbox** row.
2. If the service reports nothing, this alert stays quiet; check that `dispatch` runs (`ServiceDown`).

## Mitigate first

The same loop shape as the [orders outbox](orders-outbox-oldest-entry-too-old.md): one loop inside
`dispatch` reads the `outbox` table in MySQL and publishes to NATS JetStream (stream `DISPATCH`).
Nothing is lost while it is stopped; entries go out in order when it works again.

1. Look at the logs of `dispatch` for `outbox relay`: the `error` field says what fails. NATS
   unreachable or the stream rejecting messages: check NATS and JetStream. MySQL errors: check the
   database; `/readyz` reports `mysql` and `nats`.
2. No errors and the age still grows: the process may be stuck. Restart the `dispatch` pods; events are
   published at least once and the bus drops repeats by event ID.
3. If it started with a deploy of `dispatch`, roll back.

## Find the cause

```sql
SELECT COUNT(*), MIN(occurred_at) FROM outbox WHERE published_at IS NULL;
```

One event that can never be published blocks those behind it, because the loop stops at the first
failure. If the same `publish event <id>` error repeats, look at that event's payload and the stream
limits.

## Escalate

If the age keeps growing 15 minutes after you started and NATS and MySQL look healthy, call the
`dispatch` team. If NATS itself is unhealthy, call whoever owns the messaging platform.

## Afterwards

Open an incident issue: orders may have waited for a courier because offers never arrived. When the
backlog has drained, check that offers that expired meanwhile were re-offered (the orders still show as
waiting in the unassigned-order metric until they are).
