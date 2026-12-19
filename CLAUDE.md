@AGENTS.md

## Claude Code specifics

- `.claude/settings.json` disables commit and PR attribution (`attribution.commit`, `attribution.pr`,
  `attribution.sessionUrl`). Keep it that way.
- Keep personal or machine-specific settings in `.claude/settings.local.json` (git-ignored).
