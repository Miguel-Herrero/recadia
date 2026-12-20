# 2026-12-20: M0 retrospective, the hand-built baseline (#1–#7)

M0 was built by hand (`built-by:hand`), with one coding agent and one human who reviewed and
merged every PR. These numbers are the baseline the flow is compared with from M1. They describe
one person and one agent on an empty repository, not a team.

| | |
|---|---|
| Issues | 7 opened by the bootstrap script, 7 closed |
| Pull requests | 10 merged (#8, #11–#19), 0 reverted; +7,943 / −67 lines, 21 commits |
| Issue opened → closed | 17 min to 1 h 44 min for #1–#5; about 11.5 h for #6 and #7, which waited overnight |
| PR opened → merged | 5 to 22 min, median 16 min |
| Merged without a human | 0 of 10: a human merged every PR |
| Broke `main` | Once: the docs build after #13, fixed by #14 |
| Cost | Not measured: there is no LLM gateway yet. M2 adds one |

**What CI caught that a laptop did not.** These are the fix commits, and all of them were differences
between environments:

- MySQL stores microseconds, Go keeps nanoseconds, so a round-trip test failed only against a real
  database (#15).
- A multi-platform build that is not pushed has no registry digest. The PR evidence assumed one
  (#16).
- Shell quoting inside a Python one-liner, in a script that needs Docker and so never ran locally
  (#18).
- The PR evidence runner called scripts directly and skipped `make`'s PATH, so `mkdocs` was
  missing (#19). The issue's whole point was that evidence runs the same way everywhere, and its
  own first run proved it did not.

**What no check caught.**

- `mkdocs --quiet` hid the warnings that `--strict` fails on, so the docs check could not fail.
  `main` went red on the next change (#14).
- Cosign 3 stopped returning the certificate subject, and the signed-image evidence printed `None`
  while passing. The check was right but its output proved nothing; a human-readable proof has to be
  read (#17).

**What was designed in, not caught.** An empty error count. With no 5xx at all, an error ratio has
no data, and the usual fix, `or vector(0)`, also reports a healthy 0 when the service sends nothing.
The SLO and the dashboard use `or (total * 0)` instead, and a lint rejects `or vector(0)` (#18).

**Limits of this baseline.**

- The local Docker socket was broken for most of M0, so images and the Grafana dashboard were
  verified only in CI.
- The agent's permission guard blocked one change: a Renovate manager for the Trivy image, because
  it touches the dependency-update policy. That image is still updated by hand.
- GitHub Pages is not enabled yet, so runbook links do not resolve.
