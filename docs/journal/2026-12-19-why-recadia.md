# 2026-12-19: Why Recadia exists

Most writing about AI agents in software delivery stops at "the agent wrote the code". The
interesting questions start after that:
- Who reviews the output, and how much?
- What counts as proof that it works?
- How does a change reach production safely, and what happens when it breaks at 21:00 on a rainy Friday?

The six-phase, two-loop map in [this post](https://sreklaoui.github.io/blog/ai-sdlc-map/) frames the
lifecycle well but leaves deployment, rollback, risk criteria, evidence and evaluation open.
Recadia is a fictional delivery company built to fill those gaps and **measure** the result on a
system realistic enough to fail in realistic ways: traffic peaks, money, legal deadlines, several
countries, flaky providers and holidays.

Starting point: docs, decisions and the M0 backlog. M0 is built by hand and measured as the baseline.
