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
