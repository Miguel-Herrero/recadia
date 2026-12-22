TITLE: Order changes are not being announced

### Hypothesis
**Hypothesis, not confirmed:** the message bus (nats) is down, so the orders outbox cannot publish.

**What would disprove it:**
- the bus accepting a test message

### Evidence
The oldest outbox entry keeps growing.
