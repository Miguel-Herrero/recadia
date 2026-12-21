# 0024. An ops gateway: agents read orders and dispatch through named, masked, audited operations

**Context.** [ADR 0009](0009-agent-access-through-tools.md) says agents read business data through an
in-house gateway of named operations, never through a database password. The observability and
Kubernetes MCP servers cannot say what happened to one order, and `orders` holds personal data: a
customer reference, the drop-off location and the free text of a cancellation. Nothing stood between
an agent and that data except the agent's own restraint.

**Decision.** A service, `ops-gateway` (owned by Platform), in the lite profile and in the two cluster
profiles, that offers a short catalog of read-only operations.

- **Catalog.** Three operations, each a fixed set of statements in the code with typed, validated
  arguments; there is no free query, and an unknown operation or argument is refused.
  `get_order` (the order and the states it went through, with times),
  `list_orders_in_state_longer_than` (the orders that have been in one state longer than a given time)
  and `get_dispatch_history` (acceptance, every offer and its outcome, the assignment). Growing the
  catalog is a code change reviewed like any other: a question an agent could not answer becomes a
  candidate operation.
- **One catalog, two doors.** The same `domain.Catalog` and the same use case answer plain HTTP
  (`GET /v1/operations`, `POST /v1/operations/{name}`) and MCP (`POST /mcp`, streamable HTTP, one JSON
  answer per request, no sessions). The MCP transport is about 150 lines in the adapter, hand-written
  rather than a library: it needs four methods (`initialize`, `ping`, `tools/list`, `tools/call`), and
  a dependency that pulls in an SDK to serve four methods is more to review than the code. Whether an
  MCP client lists exactly the HTTP operations is checked by `make evidence AC=m4-ops-gateway-read`.
- **Masking is in the use case, not in the adapters.** The reader returns raw records; one type,
  `domain.Masker`, turns them into rows. A customer or courier reference becomes a pseudonym
  (`cust_…`, `courier_…`: HMAC-SHA-256 under a key the agent never sees, so the same reference is
  always the same pseudonym and cannot be reversed or tabulated). A location is rounded to two
  decimals, about a kilometre, so the area stays useful. Free text is never read from the database,
  only its length. No argument turns masking off: a reveal with a human-written reason is its own
  issue.
- **Identity and purpose on every call.** A call names `caller` (`agent:builder`) and `purpose`
  (`issue:<number>` or `alert:<name>`; a fixed shape, so it cannot carry free text). Without them it
  is refused (HTTP 403, an MCP tool error). Over MCP they are tool arguments, because a client
  connects once and the issue changes.
- **Audit.** Every call, answered or refused, is a row in `audit_log` (own database `recadia_ops`):
  time, caller, purpose, operation, the arguments (only values of the shape the operation accepts,
  see Consequences; cut to 1000 bytes), outcome and number of rows. The write happens before the answer leaves; if it fails the call is **not answered**
  (HTTP 503) and `ops_gateway_audit_failures_total` counts it. The gateway's account can only
  `INSERT`. Requests that never become a call, because the browser headers or content type are wrong,
  are not recorded.
- **Limits.** Each operation has a row limit (50 to 100) and a time limit (3 to 5 s). A call over
  either is cut and says so (`cut.by` is `rows` or `time`); a cut by time returns no rows, since half
  an answer can mislead. `OPS_MAX_ROWS` and `OPS_TIME_LIMIT` can only lower the limits. The longest
  time limit is also given to MySQL as `max_execution_time` for every statement of the gateway's pools,
  so a statement that outlives its call is stopped by the server and not left running.
- **Reading the services' databases directly, read-only.** The gateway reads the databases of `orders`
  and `dispatch` instead of calling their APIs, because they have no API that answers these questions
  and the issue is to look, not to change them. In the lite profile it does so as `ops_reader`, a
  MySQL account with `SELECT` on named columns only (`services/ops-gateway/grants.sql`): not an
  order's idempotency key, not the payload of any event (it holds the customer's data in clear), not
  the queues and bookkeeping tables, not the pickup coordinates dispatch keeps. It cannot write
  anything. The state history is read from the type and time of the order events in `orders`'
  outbox, since `orders` keeps only the current state. A second account, `ops_audit`, can only insert
  into the audit log. `make up` creates both (`platform/lite/ops-gateway-init.sh`).
- **Not reachable from a web page.** Requests with an `Origin` header or a content type other than
  JSON are refused, and the port is published on the loopback only.

**Consequences.**
- **The caller is claimed, not proven.** Anyone who can reach the port can say they are
  `agent:builder`. The audit log is a record of what was said. Real identity and short-lived tokens
  are the Keycloak work of E14, and until then the loopback binding is the only access control.
- **The cluster profiles are weaker.** The kind and `full` clusters only have the MySQL root account,
  so there the gateway connects as root and its masking key is derived from the root password. What
  keeps it read-only there is the code (only the statements in `mysql.go` reach the database), not a
  grant. A grant for those profiles, and a Secret of its own, are a follow-up.
- **Two queries scan.** `orders` has no index on `(state, updated_at)` and its outbox none on
  `aggregate_id`, so `list_orders_in_state_longer_than` and the history of `get_order` scan their
  tables. That is fine at lite volumes and is bounded by the time limit, but it is the first thing to
  go at volume; adding indexes is a change to the owners' schemas and goes to Logistics through an
  issue.
- **The state history lasts as long as the outbox rows do.** If `orders` starts pruning published
  events, the history of old orders shrinks.
- **The pseudonyms are only as secret as the key.** The lite key is in `.env.example`; anyone who has
  it can recompute a pseudonym for a reference they already know. That is the point of the lite
  profile and not a property to rely on elsewhere.
- **The audit log is not a place to store free text.** What it keeps of a call is limited to shapes:
  - *Caller and purpose* keep their fixed shapes, else `(invalid)`.
  - *Operation name:* an unknown name is recorded, so an attempt such as `run_sql` stays visible, but
    only if it is lower-case letters and underscores, at most 40 characters, with no digits. Any
    other name (`run_sql2`, a sentence, a phone number) is recorded as `(invalid)`.
  - *Argument values:* a value is recorded only if it has the shape its operation accepts for that
    argument (an order id, a state of the enum, a duration, a city, a count). Anything else is
    `(invalid)`, and such a call is refused anyway. Every value of an unknown operation, or of an
    argument the operation does not have, is `(invalid)`; an argument name must have the operation-name
    shape too, else it is recorded as `(invalid)`.
  - So the log shows what was asked for, and nothing a caller chose freely beyond a short lower-case
    word. That word is the one residual channel; the rule above bounds it to 40 characters without
    digits. `m4-ops-gateway-masking` step 6 checks it.
- **No alert on audit failures yet.** The counter exists; an alert needs a runbook and a threshold
  from real use. `ServiceDown` covers the gateway being gone.
- The builder's contract does not list the gateway: connecting an agent is a change to its contract,
  which is always `risk:high`.
