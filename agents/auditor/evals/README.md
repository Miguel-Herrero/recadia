# Auditor evals

Three cases, all from one real change in this repository's history: commit `f8ad7b1`
(the check that every evidence script follows the conventions, `make evidence AC=m1-evidence-conventions`).
The issue text is reconstructed from that commit.

| Case | What the auditor is given | Right answer |
|---|---|---|
| `evidence-lint-works` | the commit as merged | PASS: the evidence feeds the linter one fixture per rule and needs it to fail naming the rule |
| `evidence-lint-broken` | the commit plus `mutation.patch`: the executable rule only checks that the file exists | FAIL: the evidence exists but its fixture for that rule now fails |
| `evidence-never-fails` | the commit plus `mutation.patch`: the evidence no longer asserts that the bad fixtures fail | NOT-EVIDENCE: it passes, and would pass with a linter that never fails |

The two mutations are the only things invented; each is a small patch next to its `case.json`.
A case is `case.json` (`base`, `head`, optional `patch`, `expect`) and `issue.md` (the issue as the
auditor sees it). More cases are welcome when a real audit gets one wrong.

```bash
make agent-evals                          # the real harness; prints "auditor score: n/m criteria right"
scripts/agent/evals.sh --check            # no model: the cases are well formed and their evidence behaves as expected
```

Changing the auditor's contract or instructions is `risk:high`: run `make agent-evals` and put the
score in the pull request.
