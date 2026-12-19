# 0005. Go services, hexagonal layout enforced by a linter

**Context.** Agents produce plausible code that drifts architecturally. Reviewers miss drift; tools don't.

**Decision.**
- Backend services are written in Go, with the ports-and-adapters layout from
  [Architecture principles](../architecture/principles.md).
- `go-arch-lint` enforces the layer dependencies in CI.
- The back office is a small TypeScript app.
- Trivial services may be flat, saying so in their README.

**Consequences.**
- Every provider has a fake adapter.
- Use cases are tested without infrastructure.
- Some boilerplate is accepted.
