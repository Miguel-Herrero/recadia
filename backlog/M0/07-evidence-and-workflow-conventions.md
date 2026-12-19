# Make "done" provable and every piece of work traceable
labels: built-by:hand, epic:E12
---
### In plain words
The whole project depends on being able to say, with proof, that a piece of work does what it
promised, and to count how work flows from request to production. That needs a common way to
attach proof to every change and to label where each piece of work came from, from the very first
change.

### Problem
The evidence convention and the issue and PR conventions are written in `docs/` but not wired into
the tooling.

### Objective
Evidence commands run the same way locally and in CI, with their output visible on the PR, and
labels and templates make every issue and PR classifiable for later measurement.

### Acceptance criteria
- [ ] `make evidence AC=<id>` runs `scripts/evidence/<id>.sh`, stores the output under `.evidence/`
      and fails on a non-zero exit.
      Evidence: `make evidence AC=m0-evidence-selftest`
- [ ] CI runs the evidence commands listed in the PR description and posts their output in the job
      summary.
      Evidence: link to a PR showing the summary
- [ ] A scheduled workflow flags open issues missing a `built-by:*` label.
- [ ] Issue forms, PR template and labels match `docs/playbook/` (already drafted; adjust if the tooling needs it).

### Out of scope
The blind auditor agent (M2). The risk classifier (M2).
