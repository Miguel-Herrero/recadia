# Recadia

**Can an AI-driven software lifecycle run a realistic company, and can you prove it with numbers?**

Recadia is a fictional last-mile delivery marketplace (customers, couriers, merchants) built as a test
bed for that question. It has high-frequency courier positions, dispatch, payments, a ledger,
invoices with legal deadlines and several countries. These are the things that break in interesting
ways under real traffic.

The flow follows the six-phase map in
[Six phases, two loops](https://sreklaoui.github.io/blog/ai-sdlc-map/):
Plan → Build → Review → Verify → Operate → Learn.

It adds the parts that map leaves open:
- **Safe deploys by agents:** canary against stable, automatic rollback, and a post-deploy
  prediction checked against metrics and logs.
- **Risk tiers applied by CI**, not by the agent that wrote the change.
- **Evidence** that a blind auditor re-runs.
- **A catalog of incidents** that can be provoked on purpose to test detection, triage and fixing.
- **Model-agnostic agents:** the same issue solved by different models and harnesses, measured the same way.

## Status

Milestone **M1** (core delivery). M0, the hand-built bootstrap, is done. See [the milestones](docs/playbook/ai-sdlc.md#milestones).

## Run it

Everything runs locally in Docker, with no cloud account:

```bash
make up    # the whole platform, healthy, on 127.0.0.1
make check # lint, architecture and tests
```

See [Local platform](docs/operations/local-platform.md), including how to set up Docker on macOS.

## Read more

- [The company](docs/company/overview.md)
- [The AI-SDLC flow and what is measured](docs/playbook/ai-sdlc.md)
- [Architecture principles](docs/architecture/principles.md) and [decisions](docs/adr/README.md)
- [Incident catalog](docs/reference/incident-catalog.md)

Recadia is fictional. Any resemblance to a real company is coincidental.
