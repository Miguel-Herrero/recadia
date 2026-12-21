# Pull request environment targets, included by the root Makefile (docs/operations/pr-environment.md).
KIND_VERSION := v0.30.0
KIND := $(BIN)/kind-$(KIND_VERSION)

.PHONY: env-up env-down env-check env-ps env-mcp

# Built with the local Go toolchain, from a pinned module version (verified by the Go checksum database).
$(KIND):
	@echo "installing kind $(KIND_VERSION)"
	@GOBIN=$(BIN) go install sigs.k8s.io/kind@$(KIND_VERSION)
	@mv $(BIN)/kind $(KIND)

env-up: docker-check $(KIND) $(ATLAS) ## Create the kind cluster with every service and its infrastructure, and wait until ready
	@scripts/env/up.sh $(KIND) $(ATLAS)

env-down: $(KIND) ## Delete the kind cluster
	@scripts/env/down.sh $(KIND)

env-ps: ## Show the pods of the kind cluster and why a pod is not ready (S=<service> adds its logs)
	@kubectl --context kind-$(or $(ENV_CLUSTER),recadia-env) -n recadia get pods -o wide
	@kubectl --context kind-$(or $(ENV_CLUSTER),recadia-env) -n recadia describe pods | grep -E '^(Name:|  Warning|  Normal +(Killing|Unhealthy))|Readiness|Last State|Reason:' || true
	@[[ -z "$(S)" ]] || kubectl --context kind-$(or $(ENV_CLUSTER),recadia-env) -n recadia logs --tail=40 deploy/$(S)

env-mcp: ## Port-forward the read-only Kubernetes MCP server to http://127.0.0.1:$(K8S_MCP_PORT) (default 8101); stop with Ctrl-C
	@echo "Kubernetes MCP server: http://127.0.0.1:$(or $(K8S_MCP_PORT),8101)/mcp"
	@kubectl --context kind-$(or $(ENV_CLUSTER),recadia-env) -n recadia port-forward --address 127.0.0.1 svc/k8s-mcp $(or $(K8S_MCP_PORT),8101):8080

env-check: ## Check that the Kubernetes manifests list every service and follow the rules (no cluster needed)
	@scripts/env/check-manifests.sh
