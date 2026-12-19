# 0006. MySQL for state, asynq for work, NATS JetStream for events

**Context.** The platform has to reproduce realistic high-volume operations: online migrations,
replicas, deferred jobs and inter-domain events.

**Decision.**
- **MySQL 8** behind ProxySQL, one schema per service.
- Atlas migrations with lint and dry run in CI; gh-ost for large tables.
- **asynq** (Redis) for work to do: tax submissions, payouts, retries.
- **NATS JetStream** for facts that happened (domain events), with protobuf schemas and Buf.
- Outbox for publishing; idempotent consumers; dead-letter paths; alerts on oldest-item age.

**Consequences.**
- No PostGIS: geo is H3 in the application plus Redis GEO.
- Two Redis roles (cache vs queue) with different persistence settings.
