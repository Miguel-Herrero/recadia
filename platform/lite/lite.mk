# Lite profile targets, included by the root Makefile.
ENV_FILE ?= $(if $(wildcard $(ROOT)/.env),$(ROOT)/.env,$(ROOT)/.env.example)
export ENV_FILE
COMPOSE := docker compose -f $(ROOT)/platform/lite/compose.yaml --env-file $(ENV_FILE) --profile services
# Infrastructure only: the services start after it is healthy and migrated.
COMPOSE_INFRA := docker compose -f $(ROOT)/platform/lite/compose.yaml --env-file $(ENV_FILE)

.PHONY: up down reset ps logs docker-check docker-clean

docker-check: ## Check that Docker is reachable and big enough
	@scripts/docker-check.sh

docker-clean: ## Free Docker build cache and dangling images; on macOS, trim the Colima VM's disks
	@scripts/docker-clean.sh

up: docker-check $(PROMTOOL) $(ATLAS) ## Start the lite profile and its services, and wait until everything is healthy
	@$(PROMTOOL) check rules $(ROOT)/platform/alerts/rules/*.yml
	@$(COMPOSE_INFRA) up -d --wait --wait-timeout 300
	@set -a; source $(ENV_FILE); set +a; platform/lite/init.sh
	@set -a; source $(ENV_FILE); set +a; platform/lite/migrate.sh $(ATLAS)
	@set -a; source $(ENV_FILE); set +a; platform/lite/rules-check.sh
	@$(COMPOSE) up -d --build --wait --wait-timeout 300
	@echo "Grafana http://127.0.0.1:$${GRAFANA_PORT:-3000}  Mailpit http://127.0.0.1:$${MAILPIT_UI_PORT:-8025}"

down: ## Stop the lite profile (data is kept)
	@$(COMPOSE) down

reset: ## Stop the lite profile and delete its data volumes
	@$(COMPOSE) down --volumes

ps: ## Show lite profile services and their health
	@$(COMPOSE) ps

logs: ## Follow lite profile logs (S=<service> for one)
	@$(COMPOSE) logs -f $(S)
