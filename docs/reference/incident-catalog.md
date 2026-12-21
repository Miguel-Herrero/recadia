# Incident catalog

These are failures that commonly happen in high-volume systems, generalised. Each one can be
**caused on purpose** (chaos experiment, a fake with a failure switched on, or a PR with a seeded
bug) to test whether the flow detects, triages and fixes it. The "Should catch it" column says which
part of the flow is on the hook.

Seeded-bug PRs are also the labelled [eval set](../playbook/ai-sdlc.md#evals).

## Seeded incidents

These incidents, each a row further down, can be started on demand in the lite profile and have a written answer. Rows not
listed here cannot be seeded yet.

| Incident (row below) | Section | Start | End | Alert that should fire |
|---|---|---|---|---|
| A service stops | Traffic, capacity and real time | `make incident NAME=dispatch-down` | `make incident-stop NAME=dispatch-down` | `ServiceDown`, within 7 min |
| Items stuck where nothing watches | Queues, events and background work | `make incident NAME=bus-down` | `make incident-stop NAME=bus-down` | `OrdersOutboxOldestEntryTooOld`, within 7 min |
| Items stuck where nothing watches | Queues, events and background work | `make incident NAME=no-couriers` | `make incident-stop NAME=no-couriers` | `DispatchUnassignedOrderTooOld`, within 15 min |

- Each incident is a file in `platform/incidents/` that says what it breaks, how to mend it and which
  alert must catch it within how long. `dispatch-down` stops one service (dispatch, because its `ServiceDown` is quiet in an idle lite city); `bus-down` stops the
  message bus and places an order whose announcement cannot leave the outbox; `no-couriers` accepts an
  order while no courier exists. The two that place an order cancel it when stopped.
- **Ground truth.** Every run writes `<name>-<start time>.json` (incident, catalog row, cause, order id
  when there is one, start and stop time, expected alert and its time limits) to `INCIDENT_TRUTH_DIR`,
  default `~/.recadia/incident-truth`. The runner refuses a directory inside the checkout: agents work in
  a worktree of it, and the answer must not be readable by whoever investigates. This keeps it out of
  their reach by location only; nothing denies reading `~` yet.
- While an incident runs, `<name>.active` in the same directory stops a second start. Stopping removes it.
- The seeded-bug PRs and the rows that need the full profile are not seeded by this.
- `make evidence AC=m4-seeded-incidents` starts each one, waits for its alert, stops it and waits for the
  alert to resolve (about 40 minutes in all, run once).

## Deploys and changes

| Incident | What the business sees | Cause | How to provoke | Should catch it |
|---|---|---|---|---|
| New version fails on one path | 3% of checkouts fail | Bug in a rarely used branch | Seeded-bug PR | Canary analysis, then rollback |
| Deploy before migration | "Unknown column" errors for minutes | Code assumes a schema that does not exist yet | Reverse the order in a PR | Expand/contract lint + canary |
| `:latest` image in tests | Test CI suddenly fails with no local change | Another component published a new schema | Pin a dependency to `latest` | Kyverno policy + lint |
| Flag flipped for everyone | Error spike with no deploy | Flag enabled at 100% without gradual rollout | Flip the flag | Change annotation + triage that looks at flags |
| Admission rejects the whole resource | The service silently stops updating | A policy rejects the full manifest for one field | Manifest violating a policy | Alert on Argo CD degraded / out of sync |
| A launched job never runs | An operation "was launched" but did nothing | Invalid field or policy, no feedback | Job with an invalid field | Verify the outcome, not the launch |

## Data and migrations

| Incident | What the business sees | Cause | How to provoke | Should catch it |
|---|---|---|---|---|
| Migration on a large table | Whole-service latency multiplies for hours | Online copy of a huge table competing with traffic | Millions of synthetic rows + ALTER | Migration dry run estimating cost + SLO |
| Migration dry run runs out of memory | Intermittent CI failures | Default memory limit on the job | Large schema + low limit | Fix agent (raise resources) |
| Lost update | Notes or history on a payment disappear | Two processes read, modify and save the whole object | Two workers on the same row | Concurrency test; optimistic locking |
| Connection pool exhausted | Cascading timeouts at peak | Small pool + a slow query | k6 + a seeded slow query | SLO + trace |
| Backup that does not restore | Discovered at the worst moment | Restore never tested | Corrupt the backup format | Scheduled restore job |
| Redis evicted without persistence | Pending jobs vanish after a restart | Queue Redis configured like a cache | Kill the Redis pod | Lost-job alert; config by use |
| Cache stampede | Database saturates when a hot key expires | All replicas recompute at once | Same TTL everywhere + peak | Jitter + single-flight |

## Queues, events and background work

| Incident | What the business sees | Cause | How to provoke | Should catch it |
|---|---|---|---|---|
| Items stuck where nothing watches | Orders or invoices sit for days | An intermediate state with no age alert | Fake tax authority stops answering | Alert on **oldest-item age** |
| Duplicate retry chains | The provider receives the same request several times | Each retry enqueues another chain with no deduplication | Retry the same item twice | asynq unique tasks + chains-per-item metric |
| Retry storm | A slow provider ends up fully down | Retries without backoff or budget | Fake with 30% 5xx | Circuit breaker + retry budget |
| Poison message | A consumer loops and lag grows | An unprocessable event retried forever | Publish a malformed event | Dead-letter + alert |
| Non-idempotent consumer | Double charge or double invoice | At-least-once delivery without deduplication | Force redelivery | Idempotency test + ledger invariant |
| Uncapped bulk action | Thousands of items resent; duplicate external submissions | Bulk button with no cap or lock | Press "resend all" twice | Cap + lock + dry run |
| Silence taken as "it stopped" | Declared fixed while still failing | Absence of logs checked instead of last event per item | Lower the log level | Triage queries state, not silence |

## External dependencies

| Incident | What the business sees | Cause | How to provoke | Should catch it |
|---|---|---|---|---|
| HTTP client without timeout | Hung workers, slow collapse | Provider stops answering, no timeout | Fake "never answers" | Timeout lint + SLO |
| Provider rate-limits (429) | Payments or tax submissions rejected at peak | `Retry-After` ignored | Fake with a low limit | Backoff honouring 429 |
| An error code freezes an item | An invoice never moves again | Transient error treated as permanent (or vice versa) | Fake returns an unusual code | Permanent/transient classification |
| Provider has no status API | Nobody knows whether something arrived | Only "submit", no "query" | Fake without a status endpoint | Periodic reconciliation |
| Provider counter overflows | Submissions fail beyond a certain number | A field with a maximum number of digits | Fake rejects numbers above 999 | Boundary test + alert |
| Payment provider down | Nobody can pay; orders stop | Single provider; no fallback | Fake provider A returns 503 / times out | Circuit breaker + routing to provider B; degraded mode for saved cards; alert on authorisation success |
| Fallback provider half-works | New cards pay, saved cards fail; support flooded | Saved-card tokens only exist at provider A | Fail A with saved cards in the mix | Explicit degraded UX + per-provider and per-card-type metrics |
| Double charge across providers | Charged at A (timed out) and at B | Retry on B without checking A's outcome | A times out after charging | Same idempotency key + query A before failing over + reconciliation |
| Fallback "nobody uses" | Removing it breaks a slice of traffic | 0% usage assumed, never measured | Remove the fallback | Fallback-usage metric before removal |

## Traffic, capacity and real time

| Incident | What the business sees | Cause | How to provoke | Should catch it |
|---|---|---|---|---|
| Rainy dinner peak | Orders slow to get a courier | Demand triples in minutes; autoscaling is late | `city-sim` demand profile | HPA + warm capacity + load shedding |
| Thundering herd of positions | Ingestion saturates after a network blip | All couriers resend at once on reconnect | Cut and restore the network | Per-courier rate limit + client jitter |
| Abusive client | Latency rises for everyone | No per-client rate limit | Script hammering the catalog | Edge rate limiting |
| Node lost | Errors during replacement | No PDB or graceful shutdown | Kill a k3d node | PDB + readiness + SLO |
| A service stops | Its part of the city stops working until it is back | The process or container exits and nothing brings it back | Stop the service's container (`make incident NAME=dispatch-down`) | `ServiceDown` alert |
| Critical path depends on a non-critical service | Checkout fails because recommendations are down | Synchronous dependency without fallback | Take down the non-critical service | Tier graph + fallback |

## Calendar and seasonality

| Incident | What the business sees | Cause | How to provoke | Should catch it |
|---|---|---|---|---|
| False "orders dropped" page on a holiday | On-call woken for nothing on Christmas Eve | Alert compares with the same hour last week | `city-sim` holiday profile | Calendar-aware expectation + annotation |
| Real drop hidden by a holiday | A broken checkout in one region goes unnoticed for hours | The holiday silence explains away a real failure; alert muted for the day | Break checkout in one city on a regional holiday | Per-city expectation, not a global mute; error-rate SLO still fires |
| False "spike" alert during a promotion | Capacity alerts and noise; someone throttles a legitimate campaign | Marketing campaign not in the calendar | Promotion profile without a calendar entry | Promotions are calendar entries; the alert links the annotation |
| Payout on the wrong day around DST | Couriers paid twice or not at all for one day | 23 h / 25 h day computed with fixed 24 h windows | Run payouts across a DST change | Time-zone and DST tests |
| Rain plus match plus Friday | Orders pile up; dispatch degrades; customers complain | Peaks stack beyond capacity | Combined `city-sim` profile | Load shedding + warm capacity + SLO |

## Supply chain and maintenance

| Incident | What the business sees | Cause | How to provoke | Should catch it |
|---|---|---|---|---|
| Malicious dependency version | Secrets exfiltrated from CI, or a backdoor in an image | Automated bump to a freshly published, compromised release | A fake package in a local registry with a malicious install script or `init()` | Minimum release age; install scripts off; dependency CI without secrets; egress-restricted build |
| Compromised CI action | CI secrets leaked | Action referenced by a mutable tag that was repointed | A local action whose tag is moved | Actions pinned by SHA; least-privilege tokens |
| Typosquatted package | Unknown code in the build | A new dependency with a name one letter off | PR adding a lookalike package | New dependency is `risk:high` + justification + review |
| Breaking change hidden in a minor bump | Subtle behaviour change in production | A library changes defaults in a minor release | Bump a fake library whose minor changes a timeout default | Tests + canary analysis; Renovate grouping that keeps bumps small |
| Certificate or key expires | Clients fail TLS; webhook signatures stop verifying | Nobody watched the expiry date | Issue a short-lived certificate | Expiry alerts weeks ahead |
| Runtime end-of-life | Security fixes stop arriving | Go or MySQL version past end of life | Pin an old version | Scheduled EOL check opens an issue |
| Disk full | Logs, traces or backups stop; the database goes read-only | Retention never configured | Fill a volume | Retention rules + disk alert |
| Stale feature flag | Two code paths diverge; a removed path is re-enabled | Flag never cleaned up | Flag past its expiry | Flag expiry report opens an issue |

## Security and abuse

All exercised only against Recadia's own local environment.

| Incident | What the business sees | Cause | How to provoke | Should catch it |
|---|---|---|---|---|
| Credential stuffing | Customer accounts taken over; orders on stolen cards | Leaked password lists replayed against login | k6 script with fake accounts and a password list | Rate limit per account/IP, lockout, breached-password check, failed-login-ratio alert |
| Layer-7 flood | Checkout slow for everyone | Many expensive requests from few sources | k6 flood on search | Edge rate limit, load shedding, alert on rejected-request ratio |
| IDOR | A courier sees other couriers' earnings | Endpoint trusts the ID in the URL | Seeded-bug PR | Ownership test in the DoD; shadow security check |
| Forged payment webhook | Orders marked paid without payment | Callback not verified | POST a fake webhook | Signature + timestamp verification; reconciliation |
| SSRF via image URL | Internal metadata or admin endpoints reached | Server fetches any URL a merchant provides | Merchant sets an internal URL | Allow-list + fetch proxy + NetworkPolicy |
| Promo or refund abuse | Margin loss; a support agent refunding friends | No velocity limits or approvals | Scripted repeated refunds | Velocity rules, approval threshold, audit review |
| Token leaked in logs | Anyone with log access can act as a user | Authorization header logged | Seeded-bug PR | Log redaction + secret scanning on logs |

## Misleading observability

| Incident | What happens | Cause | Should catch it |
|---|---|---|---|
| Queue metric lies | Dashboard shows 0 pending while hundreds wait | The gauge is computed in another replica or process | Cross-check against the source of truth (the database) |
| Double counting per replica | Figures come out ×N | Gauge summed across replicas | PromQL review; rule tests |
| Absent series becomes zero | The alert can never fire | `or vector(0)`, or absence treated as zero | Explicit absence alert |
| `increase()` across subtraction | Negative or impossible numbers | Extrapolation over different counters | Rule tests with synthetic data |
| Unstructured logs | Triage cannot filter by field | Global logger misconfigured | Log format lint |
| Logs from two environments mixed | Triage investigates non-production errors | No environment filter | Mandatory environment label |
| Noisy alert everybody ignores | The real incident drowns | Badly calibrated threshold; known noise | Fatigue report + silences with expiry |

## Money, tax and personal data

| Incident | What the business sees | Cause | Should catch it |
|---|---|---|---|
| Double charge | Customers charged twice | Checkout retried without idempotency key | Ledger invariant + test |
| Refund without charge | Money returned that was never taken | Payment state out of sync with the provider | Daily reconciliation |
| Gap in invoice numbering | Legal non-compliance | Number reserved, then the submission failed | Numbering invariant + alert |
| Invoice past its legal deadline | Potential fine | Stuck items (see above) with no deadline alert | Alert on the legal deadline, not on technical age |
| Payout in the wrong time zone | Couriers paid for the wrong day | Date computed in UTC instead of local time | Time-zone tests |
| Personal data in logs | Phones and addresses visible in Loki | Logging a whole object | Personal-data linter + redaction + selective erasure |
| Undeclared new column | Personal-data CI blocks it, or worse, does not | Column added without classification | Personal-data linter in CI |

## Process and agents (what the flow itself can get wrong)

| Incident | What happens | Should catch it |
|---|---|---|
| Agent fixes the symptom, not the cause | The incident returns a week later | Evidence auditor + recurrence metric |
| Agent "verifies" with its own claim | PR approved with no real proof | Blind auditor re-runs the command |
| Bug measured with the bug's own data | The evidence says all is well because it reads the corrupted value | Evidence must come from another system |
| Agent raises a threshold to silence an alert | Alert stops; the problem stays | Alert changes are high risk |
| Agent edits its own instructions or permissions | Privilege escalation | Those paths are always high risk + CODEOWNERS |
| Two agents on the same files | Conflicts and overwritten work | One agent per issue and branch; lock |
| Duplicate fix for a problem that already has an open PR | Two PRs for one problem | Search open PRs before starting |
| Runaway cost | An agent in a loop burns its budget | Per-key budget in LiteLLM + alert |
| Agent query hits the primary database | Latency spike caused by debugging | Read cost guards: replicas, time limits, caps |
| Agent reveals personal data "to debug" | Personal data in an issue or a PR | Reveal needs a human-written reason; masked by default |
| Injected instructions in a log line or complaint | The agent acts on text from the outside world | Tool output treated as data; seeded injection cases |
| Agent uses a production token in Verify | Test actions hit real data | Tokens scoped per environment |
