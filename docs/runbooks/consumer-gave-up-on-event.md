# Consumer gave up on an event

**Alert:** `ConsumerGaveUpOnEvent` · **Severity:** ticket · **Owner:** the team that owns the `job`

## What it means

A service tried to handle an event several times, or found it can never be handled, and stopped
trying. That is on purpose, so one bad event does not block the ones behind it, but the event is now
**not processed by that service**: an order that never reaches dispatch, a courier position that is
never stored. Nothing else looks broken, which is why this alert exists. The alert names the service
(`job`) and the kind of event (`event_type`).

## Is it real?

1. In Grafana Explore, what was given up on and why:

    ```promql
    sum by (job, event_type, consumer, reason) (increase(consumer_events_given_up_total[1h]))
    ```

    | `reason` | Meaning |
    |---|---|
    | `max_deliveries` | The handler kept failing until the attempts (`MaxDeliver`) ran out. Usually a dependency was down for too long, or the event triggers a bug |
    | `invalid` | The handler said the event can never succeed (bad data) |
    | `malformed` | The message could not be decoded; `event_type` is `unknown` |

2. A single `max_deliveries` right after a deploy or a dependency outage is the likely cause; the
   event is safe to replay once the dependency is back. Several, or `invalid`, point at a producer or
   a bug: replaying will fail again until that is fixed.

## Mitigate first

1. `max_deliveries`: check the dependency the handler calls (`/readyz` of the service, its
   dashboard). Replay (below) only once it is healthy.
2. `invalid` or `malformed`: find the producer's last deploy and roll it back. Do not replay.
3. If a deploy of this service started it, roll back first, then replay.

## Find the cause and the event

The service logs `giving up on event after the last attempt` (or `dropping event that can never
succeed`) with `event_id`, `event_type`, `stream`, `stream_seq` and the last `error`. In Grafana
Explore, Loki:

```logql
{service="<job>"} |= "giving up on event"
```

## Replay the event (lite profile)

JetStream keeps the event in its stream for seven days; replaying publishes a copy of it again. It is
safe because every consumer is idempotent by event ID. The commands use the `nats` CLI from a
throwaway container on the lite network (`make up` first). Take `stream` and `stream_seq` from the log
line above, and `subject` from the `event_type`:

1. Read the event:

    ```sh
    docker run --rm --network recadia_default natsio/nats-box \
      nats --server nats://nats:4222 stream get <stream> <stream_seq> --json
    ```

    `data` is the event, base64-encoded; `subject` is where it was published.
2. Publish it again, with the same `Event-Type` header and no message ID (a message ID inside the
   10-minute duplicate window would make JetStream drop it):

    ```sh
    docker run --rm --network recadia_default natsio/nats-box \
      nats --server nats://nats:4222 pub <subject> -H Event-Type:<event_type> "$(echo '<data>' | base64 -d)"
    ```

3. Check it worked: the service logs no new `giving up on event`, and the effect of the event shows up
   (an offer for an order, a stored position). `consumer_events_given_up_total` must not grow.

Replay creates a new stream entry, so an event that fails again is counted again. This runbook does
not cover production: there the same two steps run with the platform's NATS credentials, held by the
team that owns messaging.

## Escalate

If the producer belongs to another team, call them: events and their schemas are owned by the
producer. If replays keep failing and the logs do not say why, call the team that owns the `job`.

## Afterwards

Write down the event ID, why it failed and whether it was replayed. If customers were affected
(an order not dispatched), open an incident issue. Automatic replay and a separate dead-letter store
are not built; JetStream's stream is the only copy.
