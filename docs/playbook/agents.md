# Running an agent

```bash
make agent ISSUE=<n>                 # the builder, on Claude Code, with its default model
make agent ISSUE=<n> MODEL=<id>      # another model for this run
make agent ISSUE=<n> RUNNER=<name>   # another harness (agents/runners/<name>.sh)
make agent ISSUE=<n> PR=<n>          # continue the agent's own open PR for that issue
make agent ISSUE=<n> BASE=<branch>   # start from an unmerged branch the issue depends on
```

After a batch of runs, `make docker-clean` gives back the disk their builds took
([Disk space](../operations/local-platform.md#disk-space)).

With `PR`, the agent works on top of that pull request's branch. Its prompt adds the current
description, the logs of the checks that failed on the last commit and the reviewers' comments,
all marked as data. The runner pushes to the same branch and replaces the description; it
refuses a pull request that is not the agent's own for that issue. This is how a `built-by:flow`
pull request stays flow when CI or a reviewer finds something.

With `BASE`, a new run starts from that branch instead of `main` and its pull request targets it.
Use it when the issue depends on another one whose pull request is still open, so the two can be
reviewed as a stack. When the base is merged its branch is deleted and GitHub retargets the
stacked pull request to `main`.

The agent gets the issue, the repository and its own instructions, and nothing from the
conversation in which the issue was planned. That is what makes a `built-by:flow` result mean
something.

## What a run does

1. **Kill switch first.** If `AGENTS_ENABLED` or `AGENT_<NAME>_ENABLED` is `false`, in the
   environment or as a repository variable, the run stops before reading the issue (exit 3).
   Neither place can override the other. If the repository variables cannot be read, it does not
   start either: the `gh` token needs **Variables: read** on the repository ([all the token's
   permissions](../operations/maintainer-token.md)).
2. **Checks the issue** is open and that no open pull request already closes it.
3. **Makes a worktree** in `.worktrees/` on a new branch `agent/<name>/issue-<n>-<run>` from the
   latest `main`. The caller's checkout is never touched.
4. **Runs the agent** through a runner adapter in `agents/runners/`, with a scrubbed environment and
   the time and cost budget from its contract.
5. **Opens a draft pull request**, pushed by the runner, not by the agent. Its description is the
   agent's final message, plus `Closes #<n>` and any evidence line from the issue the agent left
   out. If the agent stopped (`STOPPED:`), made no commit, ran out of budget or put AI attribution
   in a commit, it comments on the issue instead (exit 4) and keeps the worktree for inspection.
6. **Keeps a record** in `.agent-runs/<run>/`:
   - `record.json`: model requested and used, harness and version, base commit, start and end,
     outcome, commits, cost, tokens and turns. It is also posted on the pull request or the issue;
   - `transcript.jsonl`: every tool call and its result, to check the agent's claims against what
     it actually ran.

## Contracts

Each agent is `agents/<name>/agent.yaml` plus its instructions ([ADR 0003](../adr/0003-model-agnostic-agents.md)).
The contract names no harness: each runner translates it. `make agents-check` validates every
contract; it rejects unknown fields, a missing instructions file, and an allowed command that would
also allow a denied one. Every agent must deny `git push`, `gh` and `sudo`.

Changing a contract or instructions is always `risk:high` ([risk tiers](risk-tiers.md)).

## What stops an agent, and what does not

| Layer | What it does |
|---|---|
| Harness rules | Claude Code runs in `dontAsk` mode: any tool or command not allowed by the contract is refused. Denied commands are refused even inside `&&` chains. Hooks are off, reads outside the worktree are blocked, and only the repository's own settings load: no user memory, plugins or MCP servers |
| Environment | No GitHub token or `gh` configuration, no SSH agent, no git credential helper, and git's push URL points nowhere. Without a credential it cannot merge, label or comment |
| GitHub | The `main` ruleset refuses direct pushes, whoever sends them |

**What is not covered yet.** The agent runs as the same operating-system user as the person who
starts it. An agent determined to read that user's keychain or SSH keys through an allowed command
(`make` runs whatever a Makefile says) is not stopped by the first two layers; the harness's
sandbox is not a security boundary either. Real isolation is a container per run with its own
identity, planned with agent identities in M2.

## Reading metrics, logs and traces

The lite profile runs an observability MCP server ([ADR 0018](../adr/0018-observability-mcp.md)),
started by `make up`. It reads Prometheus, Loki and Tempo through Grafana with a read-only service
account, so an agent can query and cannot change anything, and it never holds a Grafana password.
The builder is not connected to it yet: that is a change to its contract.

| | |
|---|---|
| Address | `http://127.0.0.1:8100/mcp` (streamable HTTP; `OBS_MCP_PORT` changes the port) |
| Credential | none for the client: the server holds the service account's token |
| Datasource UIDs | `prometheus`, `loki`, `tempo` |

A runner connects by listing it as an MCP server of the harness. For Claude Code:

```bash
claude mcp add --transport http recadia-observability http://127.0.0.1:8100/mcp
```

For another harness, point its MCP configuration at the same URL with the streamable HTTP
transport. Then, for example:

- `query_prometheus` with `datasourceUid: prometheus`, `expr: target_info{job="orders"}`,
  `queryType: instant`, `endTime: now`;
- `query_loki_logs` with `datasourceUid: loki`, `logql: {service_name="orders"}`;
- `tempo_traceql-search` with `datasourceUid: tempo`, `query: { resource.service.name = "orders" }`;
- `search_dashboards` and `alerting_manage_rules` (`operation: list`, `datasource_uid: prometheus`
  for the Prometheus alert rules).

Logs come from `log-shipper`, which forwards every container's stdout to Loki labelled
`service_name`. Writes are refused by Grafana itself, not only hidden:
`make evidence AC=m2-obs-mcp-no-write`.

## Runners

| Runner | Harness | Notes |
|---|---|---|
| `claude-code` | Claude Code, headless (`claude -p`) | Runner A. Uses the signed-in Claude Code session |
| `fake` (`scripts/agent/testdata/runners/`) | none | For the evidence: scripted outcomes, no model call |

A runner reads `RUN_DIR`, `WORKTREE`, `PROMPT_FILE`, `CONTRACT`, `MODEL` and `MAX_USD`, and writes
`$RUN_DIR/runner.json` with `harness`, `harness_version`, `models_used`, `cost_usd`,
`input_tokens`, `output_tokens`, `turns` and `final_message`.
