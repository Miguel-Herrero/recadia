TITLE: One part of the city stopped answering

### Hypothesis
**Hypothesis, not confirmed:** the dispatch service is not running: its container exited and it stopped reporting.

**What would disprove it:**
- dispatch answering its health check

### Evidence
`up{job="dispatch"}` is 0 since the alert started.
