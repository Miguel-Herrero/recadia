# Lite profile targets, included by the root Makefile.
ENV_FILE ?= $(if $(wildcard $(ROOT)/.env),$(ROOT)/.env,$(ROOT)/.env.example)
export ENV_FILE
COMPOSE := docker compose -f $(ROOT)/platform/lite/compose.yaml --env-file $(ENV_FILE) --profile services
# Infrastructure only: the services start after it is healthy and migrated.
COMPOSE_INFRA := docker compose -f $(ROOT)/platform/lite/compose.yaml --env-file $(ENV_FILE)

.PHONY: up-lite down-lite reset ps logs docker-check docker-clean

docker-check: ## Check that Docker is reachable and big enough
	@scripts/docker-check.sh

docker-clean: ## Free Docker build cache and dangling images; on macOS, trim the Colima VM's disks
	@scripts/docker-clean.sh

# `make up` and `make down` choose between this profile and the full one (PROFILE=lite|full, root Makefile).
up-lite: docker-check $(PROMTOOL) $(ATLAS)
	@$(PROMTOOL) check rules $(ROOT)/platform/alerts/rules/*.yml
	@set -a; source $(ENV_FILE); set +a; platform/lite/service-down-gate.sh disarm
	@$(COMPOSE_INFRA) up -d --wait --wait-timeout 300
	@set -a; source $(ENV_FILE); set +a; platform/lite/init.sh
	@set -a; source $(ENV_FILE); set +a; platform/lite/migrate.sh $(ATLAS)
	@set -a; source $(ENV_FILE); set +a; platform/lite/ops-gateway-init.sh
	@set -a; source $(ENV_FILE); set +a; platform/lite/obs-mcp-init.sh
	@platform/lite/build.sh
	@# ServiceDown is switched on once the services run, also when they failed to start: then it reports them.
	@set -a; source $(ENV_FILE); source $(ROOT)/platform/lite/.state/obs-mcp.env; set +a; \
	  status=0; \
	  $(COMPOSE) up -d --wait --wait-timeout 300 || status=$$?; \
	  platform/lite/service-down-gate.sh arm || status=1; \
	  exit $$status
	@set -a; source $(ENV_FILE); set +a; platform/lite/rules-check.sh
	@echo "Grafana http://127.0.0.1:$${GRAFANA_PORT:-3000}  Mailpit http://127.0.0.1:$${MAILPIT_UI_PORT:-8025}  Observability MCP http://127.0.0.1:$${OBS_MCP_PORT:-8100}/mcp  Ops gateway http://127.0.0.1:$${OPS_GATEWAY_PORT:-8085}/mcp"

# The scenario is played by the city-sim service `make up` starts. SEED and SPEED replace the scenario's own.
.PHONY: sim sim-usage
sim-usage:
	@[[ -n "$(SCENARIO)" && -f "$(ROOT)/services/city-sim/scenarios/$(SCENARIO).json" ]] || { \
	  echo "usage: make sim SCENARIO=<name>; scenarios: $$(ls $(ROOT)/services/city-sim/scenarios | sed 's/\.json$$//' | tr '\n' ' ')"; exit 2; }

sim: sim-usage up-lite ## Play a city-sim scenario against the lite profile: make sim SCENARIO=<name>
	@scripts/sim.sh "$(SCENARIO)" "$(or $(SEED),0)" "$(or $(SPEED),0)"

# Seeded incidents (docs/reference/incident-catalog.md#seeded-incidents): the ground truth of each run
# goes to INCIDENT_TRUTH_DIR (default ~/.recadia/incident-truth), outside the checkout.
.PHONY: incident incident-stop
incident: ## Start a seeded incident in the lite profile: make incident NAME=<name> (names: scripts/incident.sh list)
	@scripts/incident.sh start "$(NAME)"

incident-stop: ## End a seeded incident and leave the city as it was: make incident-stop NAME=<name>
	@scripts/incident.sh stop "$(NAME)"

down-lite:
	@$(COMPOSE) down

reset: ## Stop the lite profile and delete its data volumes
	@$(COMPOSE) down --volumes

ps: ## Show lite profile services and their health
	@$(COMPOSE) ps

logs: ## Follow lite profile logs (S=<service> for one)
	@$(COMPOSE) logs -f $(S)
