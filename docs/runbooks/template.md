# How to write a runbook

Use this when you add an alert. The runbook is written for someone woken up at night who does not
know the service: they should be able to decide in five minutes whether customers are affected and
what to do first.

## 1. Create the page

Copy the skeleton below to `docs/runbooks/<alert-in-kebab-case>.md` and add it to the table in
[Runbooks](index.md) and to the `nav` in `mkdocs.yml`.

## 2. Link it from the alert

```yaml
annotations:
  summary: "{{ $labels.job }}: what is wrong, with the number that matters."
  runbook_url: https://miguel-herrero.github.io/recadia/runbooks/<alert-in-kebab-case>/
```

`make alerts-check` fails until the page exists.

## 3. Fill in the skeleton

Keep every section. If one does not apply, say why in one line rather than deleting it.

```markdown
# <Alert name>

**Alert:** `<AlertName>` · **Severity:** page | ticket · **Owner:** the team that owns the `job`

## What it means

One paragraph, in terms of customers, couriers or merchants, not metrics. What are they
experiencing right now?

## Is it real?

1. Open the dashboard filtered to the service: <link with ?var-job=...>.
2. The query that fired, to paste in Grafana Explore.
3. What a false alarm looks like (a deploy, a load test, a single noisy client), and how to tell.

## Mitigate first

Ordered steps that reduce harm before you understand the cause: roll back the last deploy, turn off
a feature flag, scale out, pause a consumer. Say how to check each one worked.

## Find the cause

Where to look next: traces of failing requests, logs with their `trace_id`, the dependency the
service waits on.

## Escalate

Who to call when the steps above do not help, and after how long.

## Afterwards

Open an incident issue if customers were affected. If the alert was noise, fix the alert, not the
runbook.
```

## Good practice

- Write the impact first. "Customers cannot place orders" decides priority; "5xx ratio 12%" does not.
- Every step is something a person can do now, with a link or a command.
- No `or vector(0)` in the queries you paste: it shows a healthy 0 when the service sends nothing.
