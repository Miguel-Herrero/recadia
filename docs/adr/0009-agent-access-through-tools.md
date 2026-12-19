# 0009. Agents access the system through scoped tools, never raw credentials

**Context.** Triage, verification and fixing need production context: metrics, logs, traces,
cluster state and business data. Giving an agent a database password or a kubeconfig makes every
mistake, and every prompt injection, as powerful as an administrator.

**Decision.**
- **Reads** go through MCP tools: observability (read-only), GitHub, Kubernetes read-only, and an
  in-house **ops gateway** of named operations. The gateway has roles and quotas, masks personal data
  by default, requires a human-written reason for a reveal, and keeps an audit log carrying both the
  agent and the human or issue it acts for.
- **Writes** go through pull requests: code, config, or production jobs (E9).
- Each agent has its own identity with short-lived, minimal-scope tokens per tool and per environment.

**Consequences.**
- Some debugging is slower than with a shell.
- Every access is attributable and measurable.
- The gateway's operation catalog becomes part of the product and grows with incidents: a
  question an agent could not answer is a candidate operation.
