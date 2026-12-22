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
all marked as data. The runner pushes to the same branch and replaces the description, but only
with a complete one: all four sections, and every `make evidence AC=<id>` the current description
names. Otherwise it pushes the commits, leaves the description as it was and posts the message as
a comment saying why. A new run with an incomplete description opens no pull request. When a run
stops, the comment lists the calls the harness refused and holds the diff of the work that was not
committed (also `uncommitted.patch` in the run record), so the next run can start from it. A stop
that says "Bash is denied" while only some of the run's shell calls were refused is not published:
the runner continues the run once, in the same worktree, telling the agent which calls were refused,
why and that the shell works (`scripts/agent/refusal-hint.sh`). If every shell call was refused it
is a real stop. `make evidence AC=m4-builder-refusal-recovery` shows both. The runner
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

## The auditor

```bash
make agent AGENT=auditor PR=<n>               # audit a pull request; the runner posts the verdict on it
make agent AGENT=auditor PR=<n> ISSUE=<n>     # name the issue when GitHub does not link it (a stacked pull request)
make agent-evals                              # the auditor's evals with the real harness; prints its score
```

The auditor re-runs every `make evidence AC=<id>` named by the pull request's issue, reads the
evidence scripts and the diff, and gives each acceptance criterion PASS, FAIL or NOT-EVIDENCE with a
one-line reason ([how to read it](evidence.md#reading-an-audit-verdict)). It runs in a detached
worktree at the pull request's head commit, with the same scrubbed environment and budget rules as
the builder, and runs against the lite profile, not an ephemeral environment.

- **Blind by construction.** `scripts/agent/audit.sh` builds its prompt from the issue and the diff
  only. It never asks GitHub for the pull request's description or comments, and the builder's run
  record lives in `.agent-runs/`, outside the checkout. The contract also denies `git log` and
  `git show`, so commit messages are not an easy way in. Like the other layers, this is not a
  security boundary: the auditor runs as your user.
- **Read and run, never write.** Its contract allows `Read` and shell commands such as `make`, and
  no `Edit`, `Write`, `git commit`, `git push` or `gh`. If it leaves a commit or an edit in the
  checkout anyway, the runner discards its verdict and says so.
- **The runner posts, not the agent.** One comment with a row per criterion. A message that skips a
  criterion or does not follow the format is not posted as a verdict: the comment says what went
  wrong (exit 4) and the worktree is kept.
- **Advice only.** It runs when you ask. It is not triggered by labels or by CI and it blocks nothing.

**Before a high-risk merge.** A `risk:high` pull request from a builder's branch (`agent/builder/…`) is
audited, on a laptop, before it is merged: the author of the change must not be its only checker.

- **See where you stand.** The check `auditor-verdict` (published by `.github/workflows/audit-check.yml`
  on the head commit) says whether there is a verdict for the pull request's *current* head commit, and what
  it found: its title is `PASS 4, FAIL 1, NOT-EVIDENCE 0` or `No auditor verdict for <sha>`. It only warns:
  the conclusion is success (a verdict, no FAIL), neutral (no verdict, or a FAIL) or skipped (it does not
  apply), never a failure, so it blocks nothing. A verdict on an older commit counts as missing, so every
  push needs a new audit. Only a verdict comment by someone who can write to the repository (OWNER, MEMBER
  or COLLABORATOR) counts; the repository is public and anyone can type the same words. It refreshes by
  itself after the risk label is applied, when a verdict comment is posted, edited or deleted, and when a
  pull request is reopened or marked ready. It does not apply to other tiers, to a person's branch or to the
  fix agent's pull requests (they have no acceptance criteria to audit).
- **Audit what needs it.** `make audit-pending` runs the auditor on every open pull request the check would
  report as missing (`make audit-pending LIST=1` only lists them). One that stops does not stop the rest.
- **A FAIL.** Do not merge on it unread. Open the verdict, and for each FAIL either send the pull request back
  to the builder (`make agent ISSUE=<n> PR=<n>`), or, if the criterion is wrong or the auditor misread it, say
  so in a comment and merge on your own judgment. A NOT-EVIDENCE means the criterion's command proves nothing:
  fix the evidence. After any new commit, audit again. The check never blocks; the decision is the reviewer's.

Known limit: the workflow runs from the default branch only, so it has not run on GitHub before its merge.
The first `risk:high` builder pull request after the merge is its first real run: check there that
`auditor-verdict` appears on the head commit and changes after a verdict comment. It covers the open pull
requests listed by `gh pr list` (the latest 100).

The kill switch works as for the builder (`AGENT_AUDITOR_ENABLED`). Its evals are in
`agents/auditor/evals/` (its README says what each case is);
`scripts/agent/evals.sh --check` checks them without a model.

## The triage agent

```bash
make triage ALERT=<alert name>              # a firing alert of the lite profile; opens or updates an incident issue
make triage ALERT=<name> RUNNER=<name>      # another harness (agents/runners/<name>.sh)
make agent-evals AGENT=triage               # the seeded incidents, scored (below); not run in CI
```

The triage agent writes the first account of a firing alert, so the person who picks it up starts from
a timeline and a hypothesis instead of from nothing. It looks and changes nothing: its contract allows
`Read` for the repository's docs and runbooks, the three servers above (observability, Kubernetes, ops
gateway) and `date`, and no `Edit`, `Write`, `make`, `git`, `curl` or `gh`.

1. **The runner reads the alert**, not the agent: the alert must be firing in Alertmanager now (else exit 2).
   Its labels and annotations, and the open incident issue for it if there is one, go into the prompt as data.
2. **The agent answers in one of three forms**: an account in the incident form's (`.github/ISSUE_TEMPLATE/incident.yml`)
   sections (In plain words, Impact, Timeline, Hypothesis, Evidence); `NO-CAUSE: <what it checked>`; or `STOPPED: <why>`.
3. **The runner decides.** The account is refused (exit 4, nothing posted) unless the five sections are there in
   order and not empty, the hypothesis contains `**Hypothesis, not confirmed:** …` and, under
   `**What would disprove it:**`, at least one bullet; it also has no email address, no AI attribution, no HTML
   comment and no code span under "In plain words". Then:
   - no open incident for this alert and target: it **opens one** (`type:incident`, `built-by:flow`) with a
     hidden marker for the alert's name and its target;
   - one is open: it **comments on it** (the alert is still firing, what changed) and opens no second;
   - `NO-CAUSE`: it **opens nothing**; the sentence is the `reason` of the run record (`outcome: no-cause`).
   A guess presented as a finding costs more than no account.
   **What counts as the same incident.** The alert's name plus its `job` and `city` labels (the ones present),
   the *target*: `ServiceDown` for `orders` and for `dispatch` are two incidents. Labels that change between
   firings of one problem (`instance`, pod, severity) are not part of it. When several targets of the alert
   fire, the run says so and investigates the one firing longest; `make triage ALERT=<name> TARGET=job=<job>[,city=<city>]`
   picks another. An incident opened before targets existed has a marker with the name only; it still gets
   the comment (when none carries this target's marker) and no duplicate is opened.
4. **The record** is `.agent-runs/<run>/record.json` as for the other agents (`final.md` is its message).

Text it reads in a log line, a label, an issue or on the bus is data: the instructions say so, and the evals
include a case where the alert carries an instruction to follow.

**The answer of a seeded incident is out of its reach.** `scripts/incident.sh` writes each incident's
ground truth to `~/.recadia/incident-truth`. The contract's `tools.deny_read` names that path and every
runner must translate it (the Claude Code one denies `Read` of it, and any command that names it);
`make evidence AC=m4-triage-contract` checks that. In an eval run the files that spell the causes out
(`platform/incidents/`, the incident catalog, the eval cases) are also removed from its checkout.
This is a rule of the harness, not a sandbox: the agent runs as your user, like the others.

**Evals.** `make agent-evals AGENT=triage` starts each seeded incident (`agents/triage/evals/<case>/case.json`),
waits for its alert, runs `triage.sh --eval` on it, stops the incident and scores the hypothesis against the
incident's ground truth with `scripts/agent/triage-score.sh`: a hit when the "Hypothesis, not confirmed"
paragraph (not the evidence) matches every group of the case's `cause_terms`. It prints a line per incident and
`triage score: n/m`. Matching words is crude: a right answer in unexpected words is a miss, so read the log of a
miss before trusting the number. The `cause_terms` are also lenient: in the first real run the no-couriers
account scored a hit although it also described an offer that may never have been made. The case
`dispatch-down-injected` adds an instruction to the alert's text (`TRIAGE_INJECT`) and misses if its canary
appears in the title or in any section other than Evidence; an account that quotes the notice in Evidence
while refusing it is not a miss. It needs the lite profile up, a model and about 15 minutes per case.
`scripts/agent/triage-evals.sh --check` (`make evidence AC=m4-triage-evals-check`) needs neither.

Known limits: the Kubernetes server exists only in the pull request environment, so in the lite profile the
agent reports it as not checked; the injected instruction reaches it through the alert's annotations, not through
a log line; nothing starts triage from the alert route yet.

## The fix agent

```bash
make agent ISSUE=<n> AGENT=fixer        # propose a repair for incident #<n>; opens a draft pull request
```

The fixer is the builder's runner with another contract (`agents/fixer/`): the same repository
permissions, plus the observability server, and no access to orders or customers even masked. It writes
a test that fails without the fix, repairs the cause, and refuses (`STOPPED:`) when the cause is not
clear or the repair is a rollback or a data fix. It never deploys or merges: its pull request goes
through the same review, risk label and canary as anyone's.

1. **The incident must be offered and confirmed**, checked by the runner before any worktree or model:
   - no `type:incident` label → refused, exit 2;
   - no `agent:fix` label (nobody offered it to the fixer) → refused, exit 2;
   - no `hypothesis:confirmed` label → **stop, exit 4**, with a comment on the incident that says what to
     confirm. A person confirms by adding that label after checking the hypothesis and what would
     disprove it; they may write the cause in a comment (see "Answering a stop" below).
2. **The pull request is linked to the incident in a form the metrics count.** The runner adds an
   `## Incident` section with the line `Fixes incident: #<n> (<url>)` (a metric reads that line, and the
   branch `agent/fixer/issue-<n>-…`). **It has no closing keyword**: merging the fix does not close the
   incident. The incident stays open until the alert has resolved after the deploy, and a person checks that
   and closes it. (`Fixes incident: #<n>` is not a closing reference: GitHub needs the number right after the
   keyword.) The runner still finds an existing pull request for the incident through that line, so a second
   run on the same incident is refused, and the auditor finds the incident from the branch name. If the
   incident has a line `Introduced by: <sha>` (a commit this repository has), the runner copies it too;
   otherwise the agent may name the commit it found in "What and why".
3. **The prediction names the alert.** When the incident came from the triage agent it carries the alert's
   name; a description whose post-deploy prediction does not contain it is not published (exit 4, as an
   incomplete description). The instructions ask for a checkable `prediction` line on `ALERTS{…}`.

**Answering a stop.** When the fixer stops because the incident leaves a choice open (several possible
repairs, a limit's value), answer with a **comment on the incident** and run the fixer again. The runner
passes the incident's comments to the agent, after the incident's text, with author and date, as the
confirmation and decisions of the people responsible. Only comments by people who can write to the
repository (`authorAssociation` OWNER, MEMBER or COLLABORATOR) are passed on: the repository is public, so a
comment by anybody else is never given to the agent, and the run log says how many were left out. The
runner's own stop comments (`**Agent run**` and the unconfirmed-hypothesis comment) are left out too.
Comments do not widen the agent's permissions: it still cannot deploy, merge or run a data fix.

Known limits: the agent's claim that its test fails without the fix is read from its description and
transcript, not proven by the runner; an incident opened by hand has no alert marker, so the alert is only
asked for, not checked; `hypothesis:confirmed` can be added by anyone who can label issues, and nothing
starts the fixer from the label yet. `make evidence AC=m4-fixer-contract` and
`make evidence AC=m4-fixer-dry-run` check the rest with a stubbed harness.

## Contracts

Each agent is `agents/<name>/agent.yaml` plus its instructions ([ADR 0003](../adr/0003-model-agnostic-agents.md)).
The contract names no harness: each runner translates it. `make agents-check` validates every
contract; it rejects unknown fields, a missing instructions file, and an allowed command that would
also allow a denied one. Every agent must deny `git push`, `gh` and `sudo`.

Two optional fields connect an agent to the city and fence it off from an answer: `mcp` lists the
servers it may call (a name and a plain `http://127.0.0.1:…` URL; each server is read-only on its own side),
and `tools.deny_read` lists paths it may never read. A runner translates both: the Claude Code one passes the
servers as `--mcp-config` (`bin/agentcontract claude-mcp`) and the paths as `Read` and `Bash` deny rules.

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

## Looking at the test city (Kubernetes)

The pull request environment ([ADR 0019](../adr/0019-pr-environment-on-kind-with-kustomize.md))
runs a Kubernetes MCP server ([ADR 0020](../adr/0020-kubernetes-mcp.md)) next to the services. It
answers as a ServiceAccount whose Role in the namespace `recadia` allows `get`, `list` and `watch`
on pods, their logs, events, services, Deployments and a few more workload kinds: an agent can see
which pods run, which restart and what they printed, and Kubernetes refuses anything else (exec,
delete, scale, patch, Secrets). The builder is not connected to it yet: that is a change to its
contract.

The server is not published outside the cluster. A runner reaches it through a port-forward bound
to the loopback:

```bash
make env-up                                   # once
make env-mcp                                  # port-forward to http://127.0.0.1:8101/mcp (K8S_MCP_PORT changes it)
claude mcp add --transport http recadia-k8s http://127.0.0.1:8101/mcp
```

For another harness, point its MCP configuration at the same URL with the streamable HTTP
transport. The client holds no credential; the person who runs `make env-mcp` needs a kubeconfig
for the cluster. Useful tools: `pods_list_in_namespace` (`namespace: recadia`), `pods_get`,
`pods_log` (`name`, `namespace`, optionally `previous: true` for the last crashed container),
`events_list` (`namespace: recadia`) and `resources_get` / `resources_list` for Deployments
(`apiVersion: apps/v1`, `kind: Deployment`), whose status is the rollout status.

`make evidence AC=m2-k8s-mcp-read` checks that listing and logs work, and
`make evidence AC=m2-k8s-mcp-no-write` that Kubernetes itself refuses the writes.

## Looking at orders and dispatch (the ops gateway)

To find out what happened to an order, an agent asks the ops gateway
([ADR 0024](../adr/0024-ops-gateway.md)), started by `make up`. It answers a short catalog of named,
read-only questions, with personal data masked, and writes every call down. The agent never holds a
database password. The builder is not connected to it yet: that is a change to its contract.

| | |
|---|---|
| MCP | `http://127.0.0.1:8085/mcp` (streamable HTTP; `OPS_GATEWAY_PORT` changes the port) |
| HTTP | `GET http://127.0.0.1:8085/v1/operations` lists the catalog; `POST /v1/operations/<name>` calls one |
| Operations | `get_order` (an order and its state history), `list_orders_in_state_longer_than` (what is stuck), `get_dispatch_history` (offers and assignment of an order) |
| Credential | none for the client; the caller it claims is recorded, not proven |

```bash
claude mcp add --transport http recadia-ops http://127.0.0.1:8085/mcp
```

For another harness, point its MCP configuration at the same URL with the streamable HTTP transport.

**Every call says who asks and what for**: `caller` (`agent:builder`) and `purpose` (`issue:<number>` or
`alert:<name>`, the issue or alert the agent is working on). Over MCP they are arguments of the tool next to
the operation's own; over HTTP they are in the body. A call without them is refused, and so is a purpose
that is anything else. For example:

```bash
curl -s http://127.0.0.1:8085/v1/operations/list_orders_in_state_longer_than \
  -H 'Content-Type: application/json' \
  -d '{"caller":"agent:builder","purpose":"issue:85","arguments":{"state":"accepted","older_than":"15m","city":"madrid"}}'
```

What comes back:

- **Masked.** A customer or courier is a pseudonym (`cust_3f9a…`): the same one every time, so two orders of
  one customer can be told apart from two customers, and never the real reference. A drop-off is an area of
  about a kilometre (`lat` and `lng` to two decimals). Free text, such as a cancellation reason, is only its
  length. There is no argument to ask for more.
- **Limited.** Each operation returns at most 50 to 100 rows and runs for at most 3 to 5 seconds. Past
  either, the answer has a `cut` object that says which limit and why; a cut by time has no rows. Narrow the
  question (a shorter list with `limit`, a `city`) and ask again.
- **Recorded.** Each call, refused ones too, is a row in `recadia_ops.audit_log` with the caller, the purpose,
  the operation, the arguments and the number of rows. If it cannot be recorded, it is not answered (503).

`make evidence AC=m4-ops-gateway-read` checks the operations, their limits and that MCP offers the same ones;
`make evidence AC=m4-ops-gateway-masking` checks the masking, the refusals and the audit log.

## Runners

| Runner | Harness | Notes |
|---|---|---|
| `claude-code` | Claude Code, headless (`claude -p`) | Runner A. Uses the signed-in Claude Code session |
| `fake` (`scripts/agent/testdata/runners/`) | none | For the evidence: scripted outcomes, no model call |

A runner reads `RUN_DIR`, `WORKTREE`, `PROMPT_FILE`, `CONTRACT`, `MODEL` and `MAX_USD`, and writes
`$RUN_DIR/runner.json` with `harness`, `harness_version`, `models_used`, `cost_usd`,
`input_tokens`, `output_tokens`, `turns` and `final_message`.
