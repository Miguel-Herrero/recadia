# Teams and ownership

Recadia is organised into fictional teams. Ownership is real in the repository: CODEOWNERS routes
reviews, and an agent working for one team cannot change another team's code or contract without
that team's approval. That friction is intended, because cross-team contracts are where real
systems break.

| Team | Owns | Cares about |
|---|---|---|
| **Logistics** | `orders`, `dispatch`, `courier-location`, `tracking`, `city-sim`, `city-view` | Orders reaching customers on time; courier utilisation |
| **Marketplace** | `catalog`, `pricing`, `notifications` | Merchants online and visible; fair delivery fees |
| **Payments** | `checkout`, `payments`, `ledger`, `risk` | Charged once, refunded correctly, ledger balanced, fraud low |
| **Fiscal** | `invoicing` | Every invoice valid, numbered without gaps, on time |
| **Ops tools** | `backoffice` | Support resolves issues fast and safely |
| **Mobile** | `apps/` (from M6) | Released app versions keep working |
| **Platform** | `edge`, `identity`, `ops-gateway`, `platform/`, `gitops/`, `agents/`, CI | Paved road, safe deploys, observability, the AI-SDLC itself |

Rules:
- Every service has exactly one owning team, declared in its README and in CODEOWNERS.
- Events and APIs are owned by the producer. Consumers propose changes through an issue to the owner.
- On-call is per team. Alerts route by the `team` label.
- In M0 all teams map to the single maintainer. The mapping exists so that later flow metrics can be
  split per team, and so that agents learn to respect boundaries.
