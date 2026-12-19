# 0002. One public monorepo

**Context.** This is a public showcase. GitHub Actions minutes, GHCR, CodeQL and secret scanning are
free for public repositories.

**Decision.** One public repository: `services/`, `platform/`, `gitops/`, `agents/`, `docs/`,
`scripts/`. Argo CD watches `gitops/`.

**Consequences.**
- Nothing confidential, ever: no real company names, data or internal tool names.
- CI must path-filter, so a docs change does not build every service.
