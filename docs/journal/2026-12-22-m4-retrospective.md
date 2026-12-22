# 2026-12-22: M4 retrospective, incidents from alert to proposed fix

M4 was built by the builder agent. A coordinating agent wrote the issues, reviewed the pull requests,
asked for fixes and merged. The maintainer had delegated the merging, and stepped in only to accept
decisions and to approve the runs with a real model.

| | |
|---|---|
| Issues | 13 closed: 6 planned, 3 left from earlier, 4 found on the way (#93, #97, #100, #102) |
| Pull requests | 13 merged, 0 reverted; +9,488 / −103 lines; 10 of 13 `risk:high` |
| PR opened → merged | 14 min to 9 h 35 min, median 51 min; the two longest waited overnight |
| Builder runs | 44 for 13 issues: 4 stopped, 28 had at least one refused call. #97 alone took 8 |
| Failed `evidence` runs in CI | 15, on 5 pull requests: #91, #92, #94, #96, #98 |
| Checked by the auditor agent | **0 of 13** |
| Cost | $22.51: builder $21.27, triage $0.91, fixer $0.33. The coordinating agent is not measured |

**What worked.** On an isolated copy with a defect put there on purpose, the chain ran with a real
model: the alert fired, triage named the cause, the fixer stopped because three repairs were possible,
and once the decision was written it proposed one that made the alert resolve
([#104](https://github.com/Miguel-Herrero/recadia/pull/104)). One case, with a stubbed GitHub and a
simulated confirmation. CI also stopped a real leak: the free text of a cancellation, with a phone
number in it, reached the ops gateway's logs in clear
([#92](https://github.com/Miguel-Herrero/recadia/pull/92)).

**What went wrong.**

- **Nobody independent checked the work.** The auditor has existed since M2 and was not run once. The
  agent that wrote the issues also reviewed and merged, ten high-risk changes included. CI evidence was
  the only other check, and the builder writes that evidence.
- **`main` was broken for two hours and nothing said so.** #96 made builds reproducible, so the probe
  in `lite-up-idempotent` stopped changing the image. Its own checks were green. An evidence script
  outside the fixed CI list runs only when a pull request names it, so the failure surfaced in #98,
  whose author had to work out that the cause was elsewhere.
- **Two green pull requests can break each other.** #103 changed the marker that #104 reads. #104's dry
  run used a marker typed by hand, so it stayed green while no real fix could have been published.
  Both now share one function.
- **Stubs hid what the first real run showed.** The triage scorer failed an agent for quoting an
  injected instruction while refusing it (#99). The fixer asked for a decision and could never read the
  answer (#104). Both had passed every stubbed check.
- **The builder gives up after a refusal.** Three of the four stops said the shell was denied when only
  one to three calls had been. Most refusals were `python3` and `bash`, which are not allowed.
  #88 changed the instructions and it happened again; #101 made the runner continue the run once. No
  builder run has stopped that way since, over six runs.
- **The Go build cache filled the laptop's disk** (27 GB), and some tests failed for lack of space
  while #97 was being built. It was emptied by hand; nothing prevents the next time.

**What changes.** The maintainer accepted all four.

1. The auditor checks every `risk:high` agent pull request before it is merged, and its verdict shows
   there. It starts by warning only, like every new check: [#108](https://github.com/Miguel-Herrero/recadia/issues/108).
   #106 does the same for the fixer's own.
2. All the evidence scripts run on `main` every night, and a failure opens an issue:
   [#109](https://github.com/Miguel-Herrero/recadia/issues/109).
3. An agent, or an evaluation of one, is not done until it has run once with a real model:
   [#110](https://github.com/Miguel-Herrero/recadia/issues/110).
4. An agent run checks the free disk space first, and says what to clean:
   [#111](https://github.com/Miguel-Herrero/recadia/issues/111).

**Limits.** The numbers come from the run records on one laptop and from GitHub. Refused calls count
what the harness reported. "Found on the way" and "went wrong" are the coordinating agent's own
reading of its own work, which is the first problem on the list.
