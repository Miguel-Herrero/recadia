# 2026-12-20: M1 hand vs flow, courier-location (#24)

`courier-location` was built twice from the same issue: by the builder agent through
`make agent` (flow, [#46](https://github.com/Miguel-Herrero/recadia/pull/46)) and in an interactive
session (hand, tag
[`m1-comparison/hand-issue-24`](https://github.com/Miguel-Herrero/recadia/tree/m1-comparison/hand-issue-24)).
Each wrote its own four evidence scripts, and each passed its own. #46 was chosen; the hand build is
kept as a tag, not merged. One issue, one service: an anecdote, not a benchmark.

| | Flow (#46) | Hand |
|---|---|---|
| Wall time | 18 min unattended, then review | 46 min writing, 15 min running evidence |
| Cost | $2.59, plus a first run that died when the laptop's disk filled (cost not recorded) | Not measured: same session as other work |
| Size, without `go.sum` | 44 files, +3,191 | 38 files, +2,479 |
| 450 couriers, 5 min | 33,750 positions, 0 lost, p99 31 ms | 33,750 positions, 0 lost, p99 20 ms |

**Where the flow won.**

- Latitude is limited to ±85.05°, the geo index's range. The hand build accepted ±90° and answered
  `500` for a position at latitude 86: a bug the flow did not have.
- The nearby query is a `POST`, so the search point stays out of URLs that proxies and traces log.
- It tested more: 30 concurrent writes to one courier, every event reaching the stream, fourteen
  kinds of invalid input. It also added its own metrics, a simulator and a CODEOWNERS entry.

**Where the flow lost.**

- **One clock for three jobs.** The phone's time decides which position is newer, whether a courier
  is still visible, and when the position is deleted. A phone more than 30 s slow makes its courier
  invisible to dispatch while they keep reporting. The hand build ordered by the phone and aged by
  the server. Both builds passed their evidence, because neither the issue nor its criteria named a
  wrong clock. Follow-up: [#48](https://github.com/Miguel-Herrero/recadia/issues/48).
- **A wrong "Not verified" item.** It said `make up` with the new service had not been exercised.
  The `lite` workflow on the same PR had run it and measured 966 MiB (amd64) and 1,011 MiB (arm64),
  within budget. The item asked a human for a decision the evidence already answered.

**What this says about the flow.** Each side caught one real problem the other missed, and neither
was caught by its own evidence: both came from reading the other build. The useful review was a
second, independent build, which costs more than a review. The cheaper version for later issues is
to put the risky assumptions, here the clocks, into the acceptance criteria before building.
