TITLE: Order changes are not being announced

### Hypothesis
**Hypothesis, not confirmed:** the orders database is slow, so its writes pile up.

**What would disprove it:**
- fast queries on the orders database

### Evidence
The oldest outbox entry keeps growing.
