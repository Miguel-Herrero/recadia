# Risk tiers

CI classifies every pull request from the paths it touches, its size and the kind of change. The
author, human or agent, may argue for a different tier in the description, but only CI applies the
label.

| Tier | When | Review |
|---|---|---|
| `risk:high` | Money, ledger or invoicing code; schema migrations; authentication and authorisation; Kyverno or network policies; alert rules and SLOs; agent instructions, permissions or evals; CI and deploy configuration; **a new dependency**; authentication, session or webhook-verification code; public API changes used by mobile apps | The human reads the **full diff**, and an adversarial review by a **different model** runs too |
| `risk:medium` | Everything not high or low | The human reads the **agent's summary and the evidence**, not the whole diff |
| `risk:low` | Docs only; tests only; dashboards; refactors fully covered by existing tests with no behaviour change; **minor or patch dependency bumps older than the minimum release age, lockfile-only, with green CI** | Agent-only review; may auto-merge when CI is green |

**Size bumps the tier one level:** more than ~400 changed lines (excluding generated code, lockfiles
and fixtures) moves low to medium and medium to high.

## Labels CI may add

- `revertible: yes/no`: a change that cannot be undone by reverting the commit (a destructive
  migration, a message already published to a third party) is never low.
- `breaks-compatibility: yes/no`: from Buf, OpenAPI diff and the migration linter.

## How the classifier is trusted

It starts in shadow mode: it labels, but nothing acts on its labels until a backtest over past PRs
(the seeded incident PRs plus clean ones) shows it would not have let a known-bad change through as
low risk. Its rules live in `platform/risk/` and changing them is itself `risk:high`.

## Shadow mode

The workflow `.github/workflows/risk.yml` runs `platform/risk/classify.sh` on every pull request when
it is opened, reopened and on every push. It replaces any earlier risk label with exactly one new
one and writes each reason, with the rule behind it, in the job summary. **Nothing depends on the
label yet:** no required check, no merge rule, no auto-merge and no second-model review reads it.

The rules are `platform/risk/rules.tsv` (path classes) and `classify.sh` (new module dependency,
size, dependency bump). In short:

- any high path class above, or a new module in a `go.mod`, gives `risk:high`;
- docs, tests and dashboards only, or a `go.mod`/`go.sum` bump of modules already required, give
  `risk:low`; everything else is `risk:medium`;
- more than 400 changed lines, not counting generated files, lockfiles and fixtures, moves the tier
  up one level.

The classifier never runs the pull request's code. Two workflows split the work, because GitHub
blocks `pull_request_target` on public repositories by default and no workflow here uses it:

- `risk.yml` runs on `pull_request` with a read-only token. It takes the classifier and its rules
  from the base commit, reads the pull request only as git data, writes the job summary and uploads
  the pull request number as an artifact. It runs from the pull request's own merge commit, so its
  output is the author's word: nothing it says is trusted except that number.
- `risk-label.yml` runs on `workflow_run` with the permission to label. It checks out the default
  branch only, fetches the pull request's head as git data and computes the label itself with
  `platform/risk/apply-label.sh` and the classifier of the default branch. It accepts a number only
  if that pull request's head is the commit the producing run was triggered for, and a label only if
  it is `risk:low`, `risk:medium` or `risk:high`. As a `workflow_run` workflow it runs from the
  default branch, so a change to it takes effect after merge.

`make evidence AC=m2-risk-backtest` (or `platform/risk/backtest.sh`) prints the tier every merged
pull request would have got and why.

To switch it on (let anything act on the label), all of these must be true:

1. The backtest has been read by a human over the pull requests merged since the classifier started,
   and no change that a human judged high came out low.
2. The classifier has labelled at least 30 real pull requests, and a human agreed with the tier of
   all but a few of them (disagreements are recorded and the rules fixed).
3. The two limits below are closed: the minimum release age and the green-CI condition for low
   dependency bumps are checked, and the money, authentication and webhook path rules match the
   directories services actually use.
4. The switch is its own `risk:high` pull request that names what starts to depend on the label.

Known limits today: the classifier sees paths and `go.mod` files only, not behaviour (a refactor
"fully covered by tests" is `medium`, not `low`); a dependency bump is `low` without checking the
release age or CI; and `revertible` / `breaks-compatibility` labels do not exist yet.
