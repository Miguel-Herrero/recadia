# The maintainer's GitHub token

`gh` on the maintainer's machine uses a **fine-grained personal access token**, limited to this
repository. These are the permissions it needs, and what each one is for. Agents never get this
token ([Running an agent](../playbook/agents.md)).

| Permission | Access | Used for |
|---|---|---|
| Metadata | Read | Required by GitHub for any fine-grained token |
| Contents | Read and write | Reading the repository; merging pull requests |
| Pull requests | Read and write | Opening draft PRs (including the ones `make agent` opens), editing descriptions, comments, marking ready, merging |
| Issues | Read and write | Creating and editing issues, labels and milestones (`scripts/bootstrap-github.sh`), comments, including an agent's stop comment |
| Actions | Read | Listing workflow runs and reading their logs |
| Variables | Read | The agents' kill switch (`AGENTS_ENABLED`, `AGENT_<NAME>_ENABLED`). Without it `make agent` refuses to start (fail closed) |
| Administration | Read and write | Only to apply or change the `main` ruleset ([repository rules](repository-rules.md)). Read is enough to show the live ruleset in the evidence |

Optional:

| Permission | Access | When |
|---|---|---|
| Variables | Read and write | To pause agents from the command line: `gh variable set AGENTS_ENABLED --body false` |
| Workflows | Read and write | Only if you push over HTTPS; pushing workflow files needs it |

**Pushes go over SSH**, with a key and a host alias in `~/.ssh/config`, so the token needs no push
rights for ordinary work.

**When something is missing,** `gh` answers `HTTP 403: Resource not accessible by personal access
token`, naming the endpoint (for example `.../actions/variables/...` means Variables). Add the
permission on the token's page: GitHub, Settings, Developer settings, Fine-grained tokens.

## Repeating this on another repository

1. A fine-grained token with access to only that repository and the permissions above.
2. `gh auth login --with-token` with it, or `GH_TOKEN` in the environment.
3. An SSH key for pushes, ideally with its own host alias so it is not mixed with other accounts.
4. In the repository's own git config, the personal identity (`user.name`, `user.email`, for example
   the `users.noreply.github.com` address).
