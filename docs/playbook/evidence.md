# Evidence

"It compiles" is not evidence, and neither is an agent saying it checked. Evidence is something
another party can re-run and get the same answer from.

## The rule

Every acceptance criterion in an issue carries the **command that proves it**, written before the
work starts:

```markdown
- [ ] Orders older than 10 minutes without a courier raise an alert.
      Evidence: `make evidence AC=orders-unassigned-alert`
```

`make evidence AC=<id>` runs `scripts/evidence/<id>.sh`, which prints what it checked and exits
non-zero on failure. The output is kept in `.evidence/<id>.txt`, ending in `PASS` or `FAIL`, and
`make` fails when the script fails.

On a pull request, the `evidence` workflow runs every `make evidence AC=<id>` written in the
description and posts each result and output in its job summary. It runs again when the
description is edited. Listing evidence that does not exist fails the job.

Some evidence needs a context only one workflow has, such as an image just pushed to the registry.
Its script says so in its header, and the PR runner reports it as skipped:

```bash
#!/usr/bin/env bash
# evidence-runs-in: images
```

Every script in `scripts/evidence/` (except the runners `run.sh` and `from-pr.sh`) has a valid id
as its file name, is executable, and says what it proves in a `# AC:` comment within its first five
lines. `make evidence-lint` enforces this, naming the script and the rule; it is part of
`make check`, so CI runs it on every change to `scripts/`.

`make evidence AC=m0-evidence-selftest` proves the runner itself: passing, failing, unknown and
skipped evidence.

## How it grows

| Milestone | What exists |
|---|---|
| M0 | `scripts/evidence/`, the `make evidence` target, and the `evidence` workflow running what the PR lists. The author writes the evidence |
| M2 | A **blind auditor** agent re-runs every evidence command, without reading the implementer's claims, and answers PASS, FAIL or NOT-EVIDENCE. It exists, run by hand against the lite profile (`make agent AGENT=auditor PR=<n>`, [how](agents.md#the-auditor)); the ephemeral environment and running it on every pull request are still to come |
| M3 | Evidence can query the environment's Prometheus, Loki and Tempo, so behaviour under `city-sim` traffic counts as evidence |

Evidence that depends on traffic names a `city-sim` scenario file. The same scenario must give the
same verdict when re-run.

## Reading an audit verdict

The auditor's comment on a pull request has one row per acceptance criterion of the issue:

| Verdict | Meaning | What to do |
|---|---|---|
| **PASS** | The evidence ran and passed, and its assertions can only hold if the criterion is met | Nothing |
| **FAIL** | The evidence fails, does not exist, or the change visibly does not do what the criterion says | Fix the change or the evidence; the reason names what failed |
| **NOT-EVIDENCE** | The evidence passes (or runs) but proves nothing: it would also pass without the change, measures a bug with the data the bug corrupts, or checks something other than the criterion | Rewrite the evidence so it fails without the change; the reason says what is missing |

When unsure between PASS and NOT-EVIDENCE the auditor says NOT-EVIDENCE. The verdict is advice from a
model that read the issue and the diff only: when you disagree, read the reason and the script
and decide. A verdict that follows no criterion, or that skips one, is not posted at all.

## What is NOT evidence

- A test the change added that would also pass without the change.
- Measuring a bug with the data the bug corrupts (if the bug writes the wrong status, counting rows
  by status proves nothing). Evidence comes from another system or another source of truth.
- Silence ("no errors in the logs") without checking the last event per entity.
- A screenshot without the command that produced it.

## Post-deploy prediction

A PR that changes runtime behaviour states, before merging, what should move after deploy and what
must not (for example, "dispatch p95 unchanged; unassigned-order age drops"). After deploy,
`make prediction-check PR=<n>` checks it against Prometheus and Loki and comments the result on the PR.

### The checkable form

A prediction a program can check is one line in a fenced block named `prediction`, under the
`## Post-deploy prediction` heading of the description:

````markdown
```prediction
promql: sum(orders_unassigned) | down | 2h
promql: histogram_quantile(0.95, sum by (le) (rate(http_server_request_duration_seconds_bucket{service_name="dispatch"}[$WINDOW]))) | < 0.4 | 15m
logql: sum(count_over_time({service_name="orders"} |= "error" [$WINDOW])) | <= 0 | 1h
```
````

Each line is `<promql|logql>: <query> | <expectation> | <window>`:

| Part | Form |
|---|---|
| **Query** | PromQL or LogQL that returns **one** number (aggregate with `sum()`, `max()`…). `$WINDOW` in the query is replaced by the window, so a rate covers the same time as the check. LogQL may contain `\|` of its own: the last two `\|` of the line split the query from the rest |
| **Expectation** | A bound: `< n`, `<= n`, `> n`, `>= n`, `== n`. Or a direction compared with the same query at the moment of the deploy: `down`, `up`, `unchanged` (within 10%) or `unchanged 5%` |
| **Window** | How long after the deploy the check is made: `15m`, `2h`, `1d`. The query is evaluated at the deploy time plus the window, and for a direction also at the deploy time |

Anything else under the heading (a sentence, a malformed line) is free text. "No runtime change" says
there is nothing to check; a description with neither is also reported.

### The check

`make prediction-check PR=<n>` reads the merged PR, evaluates each line and posts **one** comment with
a row per line:

| Verdict | Meaning |
|---|---|
| **held** | The query returned a number and the expectation is true |
| **broken** | The query returned a number and the expectation is false |
| **could not be checked** | Anything else, with the reason: no data, more than one series, Prometheus or Loki unreachable, window not over yet, a line that does not parse, free text. It is never reported as held |

It reaches Prometheus and Loki through the datasource proxy of the Grafana of the environment, the
same Grafana the [observability MCP server](../adr/0018-observability-mcp.md) reads
(`GRAFANA_URL`, default `http://127.0.0.1:3000`; `GRAFANA_TOKEN` if it needs one). The deploy time is
the time the PR was merged unless `DEPLOYED_AT` says otherwise. It does not roll anything back (the
canary does) and it is run by hand: the full profile's cluster lives on a laptop, so no GitHub Actions
job can reach it. The full profile does not yet run Prometheus and Loki in the cluster, so today the
check reads the lite profile's Grafana.
