# Lessons from running assisted code review

These are generalised findings from a real pilot that ran LLM-based review checks in CI. They shape
how Recadia's Review phase is built.

1. **One check per concern** (observability, performance, contracts, personal data…), not a single
   session with several "lenses". The single session saved tokens but lost recall and added false
   failures. A verifier on top cost more without improving precision.
2. **New checks start in shadow mode.** They run and record but neither comment nor block. They are
   switched on only when they **prove, on real cases**, that they catch a real problem. Each check has
   a registry entry with its owner, the evidence that justifies it, when it activates and **when it
   is retired**. No check goes in just because it sounds useful.
3. **Warn, do not block**, plus a Ship / Show / Ask label. These correspond to low, medium and high risk.
4. **A PR classifier with labels** (`revertible`, `breaks-compatibility`) read from the diff,
   validated by a **backtest over historical merges**: find the real positives and count the false ones.
5. **An eval harness** (`make eval`) over cases a human labelled. The metric is recall minus false
   failures, with confidence intervals. With few cases, a tie is a tie.
6. **Record the model and the harness on every run.** Without them, a bad result cannot be
   attributed to the check or to a weaker model.
7. **Measure models through the same harness CI will use.** The same model scored noticeably better
   through an interactive CLI than through the CI harness, so choosing a model from the CLI misleads.
8. **Cost per run** comes from LiteLLM's price map. A mid-size model was about six times cheaper
   than a large one at the same quality. A small one was about a hundred times cheaper, but some of
   its runs returned no verdict.
9. **"Smart" risk signals must be measured too.** A code-graph risk ranking, backtested with SZZ
   (trace each fixed bug back to the commit that introduced it), did no better than chance. Counting
   added lines did much better.
10. **Programme metrics:** change failure rate, time to merge and review cycles. A trap to avoid: a
    review that arrives while the PR is still a draft shows zero waiting time.

**Applied in Recadia:**
- The Review gate is the CI risk classifier plus per-concern checks, all born in shadow mode.
- The seeded incidents in the [incident catalog](incident-catalog.md) are the labelled eval set.
