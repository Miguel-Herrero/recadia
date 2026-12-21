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
must not (for example, "dispatch p95 unchanged; unassigned-order age drops"). After deploy a job
checks it against Prometheus and Loki and comments the result on the PR.
