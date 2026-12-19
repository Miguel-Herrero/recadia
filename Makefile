# One way to build, lint and test every Go module in the workspace.
SHELL := /usr/bin/env bash
.SHELLFLAGS := -euo pipefail -c

ROOT      := $(CURDIR)
BIN       := $(ROOT)/bin
MODULES    = $(shell go list -m -f '{{.Dir}}')
# Pinned linter, built with the local Go toolchain so it can read its export data.
GOLANGCI_LINT_VERSION := v2.16.0
GOLANGCI_LINT := $(BIN)/golangci-lint-$(GOLANGCI_LINT_VERSION)

.PHONY: help lint arch test check evidence tools clean docs docs-build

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
		(cd "$$m" && $(GOLANGCI_LINT) run ./... && $(BIN)/httptimeout ./...); \
	done

arch: ## Hexagonal layering (go-arch-lint) on every module with a .go-arch-lint.yml
	@found=0; for m in $(MODULES); do \
		if [[ -f "$$m/.go-arch-lint.yml" ]]; then found=1; \
			echo "arch: $${m#$(ROOT)/}"; \
			GOWORK=off go -C tools tool go-arch-lint check --project-path "$$m" --output-color=false; \
		fi; \
	done; [[ $$found == 1 ]] || echo "arch: no services yet"

test: ## Unit tests with the race detector on every module
	@for m in $(MODULES); do \
		echo "test: $${m#$(ROOT)/}"; \
		(cd "$$m" && go test -race -count=1 ./...); \
	done

check: lint arch test ## Everything the Go CI job runs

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
	@NO_MKDOCS_2_WARNING=1 $(DOCS_VENV)/bin/mkdocs build --strict --quiet

clean: ## Remove build output and local evidence
	@rm -rf bin .evidence

include platform/lite/lite.mk
