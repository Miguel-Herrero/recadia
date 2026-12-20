# Consumer failures

**Alert:** `ConsumerFailureRatioHigh` · **Severity:** ticket · **Owner:** the team that owns the `job`

## What it means

For fifteen minutes, more than 10% of the events (NATS) or tasks (asynq) a service processes have
failed. Work is not happening: an order created but never indexed, a courier assigned but not
notified. Failed events are retried, so the backlog grows until they stop failing or run out of
attempts.

## Is it real?

1. On the [Service RED dashboard](http://localhost:3000/d/recadia-service-red), **Failure ratio**
   shows the consumer, and **Messages per second** whether anything is processed at all.
2. In Grafana Explore, failures by reason:

    ```promql
    sum by (messaging_destination_name, error_type) (rate(messaging_process_duration_seconds_count{job="<job>", error_type!=""}[5m]))
    ```

3. `error_type` says what happened:

    | `error_type` | Meaning | Retried? |
    |---|---|---|
    | `retry` | The handler failed; the event or task will be tried again | Yes |
    | `invalid` | The event can never succeed (bad data); it was dropped | No |
    | `malformed` | The message could not be decoded; it was dropped | No |
    | `skip_retry` | The task can never succeed; asynq archived it | No |
    | `ack_failed` | Processed, but the acknowledgement was lost; it will be redelivered | Yes |

## Mitigate first

1. `retry`: a dependency is failing. Check the service's `/readyz` and the dependency's dashboard.
   Retries resume on their own once it recovers.
2. `invalid`, `malformed` or `skip_retry`: a producer is sending data this consumer cannot use. Find
   the producer's last deploy and roll it back. Dropped events are lost to this consumer.
3. If a deploy of this service started it, roll back.

## Find the cause

Logs carry `event_id` and `trace_id`: `dropping event that can never succeed` and `event failed; will
retry` say why.

## Escalate

If the producer belongs to another team, call them: events and their schemas are owned by the
producer.

## Afterwards

If events were dropped, list their IDs from the logs and decide with the producer whether to
republish them.
