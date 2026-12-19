# 0008. M0 is built by hand; everything after goes through the flow

**Context.** The flow needs a platform to run on, and the platform cannot be built by a flow that
does not exist yet.

**Decision.**
- M0 is built interactively with Claude and its issues are labelled `built-by:hand`.
- From M1 onwards every change enters as an issue and goes through the flow, labelled `built-by:flow`.

**Consequences.**
- Flow metrics exclude `built-by:hand`.
- Exceptions after M0 are labelled and explained.
