# Publish the engineering docs as a website
labels: built-by:hand, epic:E3
---
### In plain words
Everything people and agents need to know about how Recadia works is written down. It should be
readable as a website and kept up to date with every change, so that nobody, human or agent, works
from an old copy.

### Problem
`docs/` exists, but it is only readable as files in the repository, and nothing catches broken links.

### Objective
The docs are published to GitHub Pages on every merge to `main`, and a pull request with a broken
internal link fails.

### Acceptance criteria
- [ ] `make docs` serves the site locally; `mkdocs build --strict` passes.
      Evidence: `make evidence AC=m0-docs-build`
- [ ] A workflow publishes to GitHub Pages on merges to `main`.
      Evidence: URL of the published site
- [ ] A PR with a broken internal link fails CI.
      Evidence: link to the failing run on a test branch

### Out of scope
Backstage TechDocs.
