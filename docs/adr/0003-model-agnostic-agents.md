# 0003. Agents are contracts; runners are swappable

**Context.** Never marry a model. Claude is used to build the project, and the flow must also run
on other models.

**Decision.** Each agent lives in `agents/<name>/`: instructions, allowed tools, permissions, default
model and evals.
- **Runner A** is Claude Code (headless, or the official GitHub Action).
- **Runner B** is an open harness through LiteLLM, with one virtual key and budget per agent, towards
  Ollama or free hosted models.

Every run records model and harness.

**Consequences.**
- Instructions must not depend on one harness's features.
- The same issue on both runners is the model comparison.
- Check provider terms: a consumer subscription may only be used from the provider's own clients.
