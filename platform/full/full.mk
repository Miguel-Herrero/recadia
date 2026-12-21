# Full profile targets, included by the root Makefile (docs/operations/local-platform.md, ADR 0021).
# `make up PROFILE=full` and `make down PROFILE=full` are the entry points; the rest help to look around.

# renovate: datasource=go depName=github.com/k3d-io/k3d/v5
K3D_VERSION := v5.8.3
K3D := $(BIN)/k3d-$(K3D_VERSION)
# The Kubernetes the cluster runs: k3s, pinned like everything else.
# renovate: datasource=docker depName=rancher/k3s
K3S_VERSION := v1.34.3-k3s1
FULL_CLUSTER ?= recadia-full

.PHONY: up-full down-full full-check full-ps full-load full-memory

# Built with the local Go toolchain, from a pinned module version (verified by the Go checksum database).
$(K3D):
	@echo "installing k3d $(K3D_VERSION)"
	@GOBIN=$(BIN) go install github.com/k3d-io/k3d/v5@$(K3D_VERSION)
	@mv $(BIN)/k3d $(K3D)

up-full: docker-check $(K3D)
	@FULL_CLUSTER=$(FULL_CLUSTER) K3S_IMAGE=rancher/k3s:$(K3S_VERSION) ENV_FILE=$(ENV_FILE) scripts/full/up.sh $(K3D)

down-full: $(K3D)
	@FULL_CLUSTER=$(FULL_CLUSTER) scripts/full/down.sh $(K3D)

full-check: ## Check the gitops/ folder and the Argo CD install without a cluster (every service, every migration, pinned versions)
	@scripts/full/check.sh

full-ps: ## Show the Argo CD applications and the pods of the full profile (S=<service> adds its logs)
	@kubectl --context k3d-$(FULL_CLUSTER) -n argocd get applications
	@kubectl --context k3d-$(FULL_CLUSTER) -n argocd get applications -o jsonpath='{range .items[*]}{range .status.conditions[*]}{.type}{": "}{.message}{"\n"}{end}{end}'
	@kubectl --context k3d-$(FULL_CLUSTER) -n argocd get pods
	@kubectl --context k3d-$(FULL_CLUSTER) -n recadia get pods -o wide
	@[[ -z "$(S)" ]] || kubectl --context k3d-$(FULL_CLUSTER) -n recadia logs --tail=40 deploy/$(S)

full-load: $(K3D) ## Load a local image into the full profile's cluster: make full-load IMAGE=<name:tag>
	@[[ -n "$(IMAGE)" ]] || { echo "usage: make full-load IMAGE=<name:tag>"; exit 2; }
	@$(K3D) image import --cluster $(FULL_CLUSTER) "$(IMAGE)"

full-memory: ## Measure what the running full profile uses (docs/operations/local-platform.md#memory-of-the-full-profile)
	@FULL_CLUSTER=$(FULL_CLUSTER) scripts/full/memory.sh
