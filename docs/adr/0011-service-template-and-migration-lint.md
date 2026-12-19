# 0011. A living service template, standalone modules, and Atlas community edition

**Context.** New services must start correct (ADR 0005). A template made of placeholder files
rots: nothing compiles or tests it, so it drifts from the rules. Two practical problems showed up
while building it:

- In one Go workspace, every module shares dependency versions. The linting tools pulled a
  six-year-old gRPC dependency into the services, and their builds changed depending on whether
  they were built inside the workspace or alone, as their container images are.
- Since v0.38, Atlas's hosted binaries require an Atlas Pro login for `migrate lint`. The community
  edition (Apache-2.0) still includes it.

**Decision.**

- The template is a real module (`platform/template/service`), built, linted, architecture-checked
  and tested in CI like any service. `make new-service` copies it and rewrites the module path and
  the service name.
- Every module builds on its own (`GOWORK=off` in the Makefile). `go.work` stays only for editors.
- Migrations use the **Atlas community edition**, at a pinned version whose checksums are
  recorded in the repository. CI lints the migrations a change adds against a throwaway MySQL,
  with data-dependent, destructive and backward-incompatible changes as errors.

**Consequences.**

- Fixing the template does not fix services already generated from it. Each fix is copied by
  hand or by an agent, and that is visible in the diff.
- Renovate does not see the Atlas binary. Updating it means adding the new checksums to
  `scripts/tools/install-atlas.sh`.
- If the community edition loses `migrate lint`, the fallback is a small in-house lint on the
  migration SQL, like the HTTP timeout analyzer.
