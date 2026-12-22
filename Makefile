# One way to build, lint and test every Go module in the workspace.
SHELL := /usr/bin/env bash
.SHELLFLAGS := -euo pipefail -c

ROOT      := $(CURDIR)
BIN       := $(ROOT)/bin
# Every module builds on its own, exactly as its container image will.
# go.work exists only so editors see every module at once.
export GOWORK := off
MODULES    = $(shell find $(ROOT) -name go.mod -not -path '*/testdata/*' -not -path '*/.git/*' -exec dirname {} \; | sort)
# Pinned linter, built with the local Go toolchain so it can read its export data.
GOLANGCI_LINT_VERSION := v2.16.0
GOLANGCI_LINT := $(BIN)/golangci-lint-$(GOLANGCI_LINT_VERSION)

.PHONY: help lint arch test test-short check evidence prediction-check evidence-lint tools clean docs docs-build new-service migrate-lint dashboards alerts-generate alerts-check agent agent-evals triage agents-check audit-pending migrate-hash

help: ## List targets
	@grep -hE '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "  %-10s %s\n", $$1, $$2}'

tools: $(BIN)/httptimeout $(GOLANGCI_LINT) ## Build the linters (pinned golangci-lint and our own)

$(GOLANGCI_LINT):
	@echo "installing golangci-lint $(GOLANGCI_LINT_VERSION)"
	@GOBIN=$(BIN) go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)
	@mv $(BIN)/golangci-lint $(GOLANGCI_LINT)

$(BIN)/httptimeout: $(shell find tools -name '*.go' -not -path '*/testdata/*') tools/go.mod
	@go build -C tools -o $(BIN)/httptimeout ./cmd/httptimeout

lint: tools ## golangci-lint and httptimeout on every module
	@for m in $(MODULES); do \
		echo "lint: $${m#$(ROOT)/}"; \
		(cd "$$m" && $(GOLANGCI_LINT) run --config $(ROOT)/.golangci.yml ./... && $(BIN)/httptimeout ./...); \
	done

arch: ## Hexagonal layering (go-arch-lint) on every module with a .go-arch-lint.yml
	@found=0; for m in $(MODULES); do \
		if [[ -f "$$m/.go-arch-lint.yml" ]]; then found=1; \
			echo "arch: $${m#$(ROOT)/}"; \
			go -C tools tool go-arch-lint check --project-path "$$m" --output-color=false; \
		fi; \
	done; [[ $$found == 1 ]] || echo "arch: no services yet"

test: ## All tests with the race detector; adapter tests need Docker (skipped without it, except in CI)
	@for m in $(MODULES); do \
		echo "test: $${m#$(ROOT)/}"; \
		(cd "$$m" && go test -race -count=1 ./...); \
	done

test-short: ## Tests that need no infrastructure
	@for m in $(MODULES); do \
		(cd "$$m" && go test -short -race -count=1 ./...); \
	done

new-service: ## Create a service from the template: make new-service NAME=<name>
	@[[ -n "$(NAME)" ]] || { echo "usage: make new-service NAME=<name>"; exit 2; }
	@scripts/new-service.sh "$(NAME)"

ATLAS_VERSION := v1.4.0
ATLAS := $(BIN)/atlas-$(ATLAS_VERSION)

$(ATLAS):
	@scripts/tools/install-atlas.sh $(ATLAS_VERSION) $(ATLAS)

# BASE=<git ref> lints the migrations added since that ref; without it, the latest one per service.
migrate-lint: $(ATLAS) ## Validate and lint migrations on a throwaway MySQL (needs Docker)
	@scripts/migrate-lint.sh $(ATLAS) $(BASE)

# DIR=<migrations dir> rehashes one directory; without it, all of them.
migrate-hash: $(ATLAS) ## Rewrite atlas.sum after adding or changing a migration
	@scripts/migrate-hash.sh $(ATLAS) $(DIR)

check: lint arch test evidence-lint ## Everything the Go CI job runs

PROMTOOL_VERSION := v3.17.0
PROMTOOL := $(BIN)/promtool-$(PROMTOOL_VERSION)
SLOTH_VERSION := v0.16.0
SLOTH := $(BIN)/sloth-$(SLOTH_VERSION)
# Every platform/alerts/slo/<name>.sloth.yml generates platform/alerts/rules/<name>-slo.rules.yml.
SLO_SPECS := $(wildcard platform/alerts/slo/*.sloth.yml)
slo_rules = platform/alerts/rules/$(patsubst %.sloth.yml,%,$(notdir $(1)))-slo.rules.yml

$(PROMTOOL):
	@scripts/tools/install-promtool.sh $(PROMTOOL_VERSION) $(PROMTOOL)

$(SLOTH):
	@scripts/tools/install-sloth.sh $(SLOTH_VERSION) $(SLOTH)

$(BIN)/alertlint: $(shell find tools/alertlint tools/cmd/alertlint -name '*.go') tools/go.mod
	@go -C tools build -o $(BIN)/alertlint ./cmd/alertlint

dashboards: ## Regenerate the Grafana dashboards from platform/observability
	@go -C platform/observability run ./cmd/gen-dashboards grafana/dashboards

alerts-generate: $(SLOTH) ## Regenerate SLO rules from their Sloth specs
	@$(foreach s,$(SLO_SPECS),$(SLOTH) generate -i $(s) -o $(call slo_rules,$(s)) 2>/dev/null;)

alerts-check: $(PROMTOOL) $(SLOTH) $(BIN)/alertlint ## Check, test and lint alert rules; fail if generated SLO rules are stale
	@$(PROMTOOL) check rules platform/alerts/rules/*.yml
	@$(PROMTOOL) test rules platform/alerts/tests/*.test.yml
	@$(BIN)/alertlint platform/alerts/rules/*.yml && echo "alertlint: every alert has a runbook page; no or vector(0)"
	@scripts/service-list-check.sh
	@$(foreach s,$(SLO_SPECS),tmp=$$(mktemp); $(SLOTH) generate -i $(s) -o $$tmp 2>/dev/null; \
	  diff -u $(call slo_rules,$(s)) $$tmp >/dev/null || { echo "$(call slo_rules,$(s)) is stale: run make alerts-generate"; rm $$tmp; exit 1; }; \
	  rm $$tmp; echo "sloth: $(call slo_rules,$(s)) matches its spec";)

$(BIN)/agentcontract: $(shell find tools/agentcontract tools/cmd/agentcontract -name '*.go') tools/go.mod
	@go -C tools build -o $(BIN)/agentcontract ./cmd/agentcontract

agents-check: $(BIN)/agentcontract ## Check every agent contract in agents/
	@$(BIN)/agentcontract check agents/*/agent.yaml && echo "agents: every contract is valid"

agent: $(BIN)/agentcontract ## Run an agent: make agent ISSUE=<n> [PR=<n>] [BASE=<branch>] (builder), make agent ISSUE=<n> AGENT=fixer (an incident), or make agent AGENT=auditor PR=<n> [ISSUE=<n>]; [RUNNER=claude-code] [MODEL=<id>]
	@if [[ "$(AGENT)" == auditor ]]; then \
		[[ -n "$(PR)" ]] || { echo "usage: make agent AGENT=auditor PR=<n>"; exit 2; }; \
		ISSUE="$(ISSUE)" RUNNER="$(RUNNER)" MODEL="$(MODEL)" scripts/agent/audit.sh "$(PR)"; \
	else \
		[[ -n "$(ISSUE)" ]] || { echo "usage: make agent ISSUE=<n>"; exit 2; }; \
		PR="$(PR)" BASE="$(BASE)" AGENT="$(AGENT)" RUNNER="$(RUNNER)" MODEL="$(MODEL)" scripts/agent/run.sh "$(ISSUE)"; \
	fi

audit-pending: $(BIN)/agentcontract ##Audit every open risk:high pull request from an agent that has no auditor verdict for its head commit: make audit-pending [LIST=1 to only list them]
	@scripts/agent/audit-pending.sh $(if $(LIST),--list)

triage: $(BIN)/agentcontract ## Run the triage agent on a firing alert (opens or updates an incident issue): make triage ALERT=<name> [TARGET=job=<job>,city=<city>] [RUNNER=claude-code] [MODEL=<id>]
	@[[ -n "$(ALERT)" ]] || { echo "usage: make triage ALERT=<alert name> (firing alerts: curl -s 127.0.0.1:9093/api/v2/alerts)"; exit 2; }
	@RUNNER="$(RUNNER)" MODEL="$(MODEL)" TRIAGE_TARGET="$(TARGET)" scripts/agent/triage.sh "$(ALERT)"

agent-evals: $(BIN)/agentcontract ## Run an agent's evals with the real harness and print its score: make agent-evals [AGENT=triage] [RUNNER=claude-code] [MODEL=<id>]
	@if [[ "$(AGENT)" == triage ]]; then RUNNER="$(RUNNER)" MODEL="$(MODEL)" scripts/agent/triage-evals.sh; \
	else RUNNER="$(RUNNER)" MODEL="$(MODEL)" scripts/agent/evals.sh; fi

evidence-lint: ## Check the conventions of scripts/evidence (id, executable, # AC: comment)
	@scripts/evidence-lint.sh

prediction-check: ## Check a merged PR's post-deploy prediction against Prometheus and Loki and comment on it: make prediction-check PR=<n>
	@[[ -n "$(PR)" ]] || { echo "usage: make prediction-check PR=<n>"; exit 2; }
	@python3 -I scripts/prediction_check.py "$(PR)"

evidence: ## Run one evidence script: make evidence AC=<id>
	@[[ -n "$(AC)" ]] || { echo "usage: make evidence AC=<id>"; exit 2; }
	@PATH="$(DOCS_VENV)/bin:$$PATH" scripts/evidence/run.sh "$(AC)"

DOCS_VENV := $(ROOT)/.venv-docs

$(DOCS_VENV)/bin/mkdocs: docs/requirements.txt
	@python3 -m venv $(DOCS_VENV)
	@$(DOCS_VENV)/bin/pip install --quiet -r docs/requirements.txt
	@touch $@

docs: $(DOCS_VENV)/bin/mkdocs ## Serve the docs site locally on http://127.0.0.1:8000
	@NO_MKDOCS_2_WARNING=1 $(DOCS_VENV)/bin/mkdocs serve

docs-build: $(DOCS_VENV)/bin/mkdocs ## Strict docs build (fails on broken links)
	@NO_MKDOCS_2_WARNING=1 $(DOCS_VENV)/bin/mkdocs build --strict

clean: ## Remove build output and local evidence
	@rm -rf bin .evidence

# The profile `make up` and `make down` act on: lite (Docker Compose, the default) or full (k3d and
# Argo CD, docs/operations/local-platform.md).
PROFILE ?= lite
$(if $(filter lite full,$(PROFILE)),,$(error PROFILE must be lite or full, not "$(PROFILE)"))

.PHONY: up down

up: up-$(PROFILE) ## Start a profile and wait until everything is healthy: make up [PROFILE=lite|full]
down: down-$(PROFILE) ## Stop a profile (lite keeps its data; full deletes its cluster): make down [PROFILE=lite|full]

include platform/lite/lite.mk
include platform/k8s/k8s.mk
include platform/full/full.mk
