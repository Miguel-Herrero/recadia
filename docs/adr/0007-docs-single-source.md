# 0007. `docs/` is the single source for people and agents

**Decision.**
- The playbook, architecture and runbooks live in `docs/` (MkDocs, published to GitHub Pages).
- Agent instructions and `CLAUDE.md` **link** to these pages instead of copying them.

**Consequences.**
- Changing the playbook changes agent behaviour, so playbook changes are reviewed like code.
