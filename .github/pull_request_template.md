## What and why

<!-- One or two sentences: what changes and why it matters. -->

Closes #

## How it was verified

<!-- One `make evidence AC=<id>` per acceptance criterion, with its result. The evidence workflow runs every one listed here and posts the output in its job summary. -->

<!-- Anything not verified goes under **Not verified:**, one bullet each, ending with where it goes: → #123, → ADR 0013, → docs/<path>.md or → accepted (the reviewer's call). -->

## Post-deploy prediction

<!-- Runtime changes only: what should move after deploy, what must not. Otherwise: "No runtime change".
     One checkable line per prediction, in a block like the one below: `<promql|logql>: <query> | <expectation> | <window>`.
     Expectation: a bound (`< 0.4`, `<= 0`, `> 10`, `>= 1`, `== 0`) or a direction compared with before the deploy
     (`down`, `up`, `unchanged`, `unchanged 5%`). Window: `15m`, `2h`, `1d`; `$WINDOW` in the query stands for it.
     Free text is reported as "could not be checked". See docs/playbook/evidence.md#post-deploy-prediction.

```prediction
promql: sum(orders_unassigned) | down | 2h
promql: histogram_quantile(0.95, sum by (le) (rate(http_server_request_duration_seconds_bucket{service_name="dispatch"}[$WINDOW]))) | unchanged | 1h
```
-->

## Risk

<!-- CI applies the risk label. If you think it is wrong, argue here. -->

## Reviewer checklist

- [ ] Definition of Done met (docs/playbook/definition-of-done.md)
- [ ] Evidence re-runnable and convincing
- [ ] Post-deploy prediction is specific enough to be wrong
