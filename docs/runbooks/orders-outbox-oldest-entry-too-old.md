# Orders outbox: oldest entry too old

**Alert:** `OrdersOutboxOldestEntryTooOld` · **Severity:** page · **Owner:** the team that owns `orders`

## What it means

Orders are being saved, but the announcement of their changes has stopped for at least four minutes
(the oldest waiting change was over two minutes old for two minutes). Customers still see their
order accepted, but nothing tells the rest of the company about it: nobody looks for a courier, and
later nobody charges or invoices. Every minute adds orders that are waiting in silence.

## Is it real?

1. Open the [Service RED dashboard](http://localhost:3000/d/recadia-service-red?var-job=orders): the
   **Outbox** row shows the age of the oldest unannounced change. A line climbing steadily is real;
   one that goes back to 0 is a stall that recovered.
2. In Grafana Explore:

    ```promql
    orders_outbox_oldest_pending_age_seconds{job="orders"}
    ```

3. A deploy or restart of `orders` can stall announcing for a minute or two. If the age is already
   falling, wait; the alert resolves by itself.
4. If the service reports nothing at all, this alert stays quiet. Check that `orders` is running and
   that its `/readyz` answers.

## Mitigate first

Announcing is done by one loop inside `orders` that reads the outbox table in MySQL and publishes to
NATS JetStream (stream `ORDERS`). Nothing is lost while it is stopped: changes stay in the table and
go out, in order, once it works again. So the aim is to get that loop running.

1. Look at the logs of `orders` for `outbox relay`: the `error` field says what fails. Then:
    - **NATS unreachable or the stream rejects messages** (`publish event`): check NATS and JetStream
      health. The loop retries every `RELAY_INTERVAL` by itself.
    - **MySQL errors** (`select pending events`, `mark event ... published`): check the database;
      `/readyz` reports `mysql`.
2. No `outbox relay` errors and the age still grows: the process may be stuck. Restart the `orders`
   pods. Restarting is safe: events are published at least once and the bus drops repeats by event ID.
3. If it started with a deploy of `orders`, roll back.
4. It worked when the age falls back to 0 on the dashboard. A long backlog drains in batches of 100
   per loop, so the age drops in steps.

## Find the cause

- Logs with `outbox relay` and the `trace_id` of the failing call.
- Count of waiting changes, from the database:

    ```sql
    SELECT COUNT(*), MIN(occurred_at) FROM outbox WHERE published_at IS NULL;
    ```

- One event that can never be published would block those behind it, since events of one order keep
  their order and the loop stops at the first failure. If the same `publish event <id>` error
  repeats, look at that event's payload and the stream limits.

## Escalate

If the age keeps growing 15 minutes after you started and NATS and MySQL look healthy, call the
`orders` team. If NATS itself is unhealthy, call whoever owns the messaging platform.

## Afterwards

Open an incident issue: customers were affected if orders waited for a courier. When the backlog has
drained, check that downstream teams got every event. If the alert was noise, fix the alert, not
this page.
