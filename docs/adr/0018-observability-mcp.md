# 0018. Grafana's MCP server, read-only, for agents to see metrics, logs and traces

**Context.** [ADR 0009](0009-agent-access-through-tools.md) says agents read observability through
a tool with its own read-only identity, never through raw credentials. Nothing like it ran in the
lite profile. Two things the issue assumed were not there: the services write their logs to stdout
only, so Loki was empty, and Tempo's MCP endpoint, which TraceQL goes through, was off.

**Decision.**
- **Server:** Grafana's `grafana/mcp-grafana`, version **0.14.0** (Apache-2.0, published by Grafana
  Labs, multi-arch), pinned as `grafana/mcp-grafana:0.14.0` in `platform/lite/compose.yaml`. Off the shelf, no code of ours. It is the version the
  evidence ran against; it reaches Tempo through Tempo's own MCP server (`tempo_traceql-search`,
  `tempo_get-trace`…) and has no Tempo flags of its own.
- **Path:** agent → MCP server → Grafana → Prometheus, Loki and Tempo. The server holds one
  credential, a Grafana service account token. Tempo's MCP server is switched on with
  `TEMPO_EXTRA_ARGS` on the `lgtm` container.
- **Identity:** the service account `obs-mcp-reader` has the **Viewer** role. `make up` creates it
  and a token (`platform/lite/obs-mcp-init.sh`), keeps the token in `platform/lite/.state/`
  (git-ignored, mode 600) and passes it to the server through the environment. A token that still
  works is reused; after `make reset` a new one is made. Nothing is committed.
- **Writes are refused twice.** The server runs with `--disable-write`, so no write tool is
  offered. That is only a convenience: the account's role is what stops a write, and
  `m2-obs-mcp-no-write` proves it by running a second server that does offer write tools with the
  same token and showing that Grafana answers 403 to a dashboard, an alert rule, a datasource and a
  silence.
- **Binding:** published on `127.0.0.1:8100` (`OBS_MCP_PORT`), streamable HTTP at `/mcp`. The
  endpoint has no login of its own: it is a loopback port, like Grafana's.
- **Logs:** a Grafana Alloy container (`log-shipper`, v1.12.0, Apache-2.0) follows every container of
  the compose project through the Docker socket and pushes the lines to Loki, labelled
  `service_name` like the metrics and traces.

**Consequences.**
- The log shipper mounts the Docker socket, which is root-equivalent on the VM. It publishes no port
  and is not reachable by agents, but it is the one container in the profile with that power. It
  uses about 230 MiB at idle, more than any other container except `lgtm` and `mysql`. The
  alternative, OTLP log export in every service, changes services owned by other teams and goes to
  them through an issue; when it lands the shipper can be deleted.
- Grafana in the lite profile has no login and treats an anonymous caller as an administrator. The
  setup script relies on it, and so does anyone who reaches port 3000. This is acceptable on a
  laptop, and does not carry over to a shared environment, where the service account would be
  created by the environment's own provisioning.
- The server is one identity for every agent, not one per agent. Per-agent identities (Keycloak) and
  the builder's access to the server are separate issues. The builder's contract is unchanged.
- Upgrading the server is a version bump in one line; `m2-obs-mcp-read` and `m2-obs-mcp-no-write`
  check the tools and the refusals again. The tool set is the server's, not ours, and can change
  between versions.
- `grafana_api_request`, a generic API tool, is offered read-only (GET) in this mode. It can read
  anything a Viewer can, which includes datasource configuration (URLs, no secrets in the lite
  profile) and dashboards.
