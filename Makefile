# Image URL to use all building/pushing image targets
IMG ?= ghcr.io/paprikacd/paprika:latest
# Freeze caller input before any $(shell ...) call. GNU Make 4.4 exports
# variables to those parse-time shells, before target-specific assignments run.
# IMG is a literal image reference, never a recursive Make expression.
override IMG := $(value IMG)
export IMG
# YEAR defines the year value used for substituting the YEAR placeholder in the boilerplate header.
YEAR ?= $(shell date +%Y)

# Get the currently used golang install path (in GOPATH/bin, unless GOBIN is set)
ifeq (,$(shell go env GOBIN))
GOBIN=$(shell go env GOPATH)/bin
else
GOBIN=$(shell go env GOBIN)
endif

# Go package directories used by controller-gen. Excludes ui/ node_modules and
# git worktrees under .worktrees/ so incomplete feature branches do not break
# generation on master.
CONTROLLER_GEN_PATHS ?= $(shell go list -f '{{.Dir}}' ./... | grep -v '/ui/' | tr '\n' ';')

# CONTAINER_TOOL defines the container tool to be used for building images.
# Be aware that the target commands are only tested with Docker which is
# scaffolded by default. However, you might want to replace it to use other
# tools. (i.e. podman)
CONTAINER_TOOL ?= docker
HELM_OUTPUT_DIR ?= charts

# Setting SHELL to bash allows bash commands to be executed by recipes.
# Options are set to exit when a recipe line exits non-zero or a piped command fails.
SHELL = /usr/bin/env bash -o pipefail
.SHELLFLAGS = -ec

.PHONY: all
all: build

##@ General

.PHONY: hooks
hooks: ## Install git pre-commit hooks for local validation.
	git config core.hooksPath .githooks
	@chmod +x .githooks/pre-commit .githooks/pre-push
	@echo "Hooks installed."

# The help target prints out all targets with their descriptions organized
# beneath their categories. The categories are represented by '##@' and the
# target descriptions by '##'. The awk command is responsible for reading the
# entire set of makefiles included in this invocation, looking for lines of the
# file as xyz: ## something, and then pretty-format the target and help. Then,
# if there's a line with ##@ something, that gets pretty-printed as a category.
# More info on the usage of ANSI control characters for terminal formatting:
# https://en.wikipedia.org/wiki/ANSI_escape_code#SGR_parameters
# More info on the awk command:
# http://linuxcommand.org/lc3_adv_awk.php

.PHONY: help
help: ## Display this help.
	@awk 'BEGIN {FS = ":.*##"; printf "\nUsage:\n  make \033[36m<target>\033[0m\n"} /^[a-zA-Z_0-9-]+:.*?##/ { printf "  \033[36m%-15s\033[0m %s\n", $$1, $$2 } /^##@/ { printf "\n\033[1m%s\033[0m\n", substr($$0, 5) } ' $(MAKEFILE_LIST)

##@ Development

.PHONY: manifests
manifests: controller-gen ## Generate WebhookConfiguration, ClusterRole and CustomResourceDefinition objects.
	"$(CONTROLLER_GEN)" rbac:roleName=manager-role crd:allowDangerousTypes=true,maxDescLen=0 webhook paths="$(CONTROLLER_GEN_PATHS)" output:crd:artifacts:config=config/crd/bases

.PHONY: generate-proto
generate-proto: ## Generate protobuf Go and TypeScript clients from proto definitions (the Insights UI package keeps its own copy).
	@echo "Generating protobuf clients..."
	@if command -v protoc-gen-go >/dev/null 2>&1 && command -v protoc-gen-connect-go >/dev/null 2>&1 && [ -x ui/node_modules/.bin/protoc-gen-es ]; then \
		go tool buf generate && \
		go tool buf generate --template buf.gen.insights-ui.yaml; \
	else \
		echo "generate-proto: protoc plugins not installed; keeping committed generated files."; \
		echo "  To enable: go install google.golang.org/protobuf/cmd/protoc-gen-go@latest"; \
		echo "             go install connectrpc.com/connect/cmd/protoc-gen-connect-go@latest"; \
		echo "             (cd ui && npm ci)  # for protoc-gen-es / protoc-gen-connect-es"; \
	fi

.PHONY: generate
generate: controller-gen generate-proto mockgen ## Generate code containing DeepCopy, DeepCopyInto, and DeepCopyObject method implementations, plus protobuf clients and mocks.
	"$(CONTROLLER_GEN)" object:headerFile="hack/boilerplate.go.txt",year=$(YEAR) paths="$(CONTROLLER_GEN_PATHS)"
	PATH="$(LOCALBIN):$(PATH)" go generate ./...

.PHONY: fmt
fmt: ## Run go fmt against code.
	go fmt ./...

.PHONY: vet
vet: ## Run go vet against code.
	go vet ./...

.PHONY: test
test: manifests generate fmt vet setup-envtest ## Run tests.
	KUBEBUILDER_ASSETS="$(shell "$(ENVTEST)" use $(ENVTEST_K8S_VERSION) --bin-dir "$(LOCALBIN)" -p path)" go test $$(go list ./... | grep -v /e2e) -coverprofile cover.out

.PHONY: test-race
test-race: manifests generate fmt vet setup-envtest ## Run tests with the race detector enabled.
	KUBEBUILDER_ASSETS="$(shell "$(ENVTEST)" use $(ENVTEST_K8S_VERSION) --bin-dir "$(LOCALBIN)" -p path)" go test -race $$(go list ./... | grep -v /e2e) -coverprofile cover.out

.PHONY: verify-generated
verify-generated: manifests generate ## Verify protobuf, CRDs/RBAC, DeepCopy, and mocks have zero tracked or untracked drift (#308 A3).
	git diff --exit-code -- api config internal/api/paprika ui/src/gen ui/packages/insights/src/gen
	test -z "$$(git status --porcelain --untracked-files=all -- api config internal/api/paprika ui/src/gen ui/packages/insights/src/gen)"

.PHONY: test-race-only
test-race-only: setup-envtest ## Run full Go race suite without re-running manifests/generate (#308 A3).
	KUBEBUILDER_ASSETS="$(shell "$(ENVTEST)" use $(ENVTEST_K8S_VERSION) --bin-dir "$(LOCALBIN)" -p path)" go test -race $$(go list ./... | grep -v /e2e) -coverprofile cover.out

.PHONY: test-race-core
test-race-core: ## Run core non-envtest Go race tests (no codegen or envtest setup).
	go test -race $$(bash hack/list-go-test-packages.sh core)

.PHONY: test-race-insights
test-race-insights: ## Run Insights and observability-gateway Go race tests.
	go test -race $$(bash hack/list-go-test-packages.sh insights)

.PHONY: test-race-envtest
test-race-envtest: setup-envtest ## Run envtest-backed Go race tests.
	KUBEBUILDER_ASSETS="$(shell "$(ENVTEST)" use $(ENVTEST_K8S_VERSION) --bin-dir "$(LOCALBIN)" -p path)" go test -race $$(bash hack/list-go-test-packages.sh envtest)

# TODO(user): To use a different vendor for e2e tests, modify the setup under 'tests/e2e'.
# The default setup assumes Kind is pre-installed and builds/loads the Manager Docker image locally.
# kubectl kuberc is disabled by default for test isolation; enable with:
# - KUBECTL_KUBERC=true
# CertManager is installed by default; skip with:
# - CERT_MANAGER_INSTALL_SKIP=true
KIND_CLUSTER ?= paprika-test-e2e

.PHONY: setup-test-e2e
setup-test-e2e: ## Set up a Kind cluster for e2e tests if it does not exist
	@command -v $(KIND) >/dev/null 2>&1 || { \
		echo "Kind is not installed. Please install Kind manually."; \
		exit 1; \
	}
	@case "$$($(KIND) get clusters)" in \
		*"$(KIND_CLUSTER)"*) \
			echo "Kind cluster '$(KIND_CLUSTER)' already exists. Skipping creation." ;; \
		*) \
			echo "Creating Kind cluster '$(KIND_CLUSTER)'..."; \
			$(KIND) create cluster --name $(KIND_CLUSTER) ;; \
	esac
	@echo "Ensuring metrics-server is installed (kind requires --kubelet-insecure-tls)..."
	@$(KUBECTL) --context kind-$(KIND_CLUSTER) -n kube-system get deployment metrics-server >/dev/null 2>&1 || { \
		$(KUBECTL) --context kind-$(KIND_CLUSTER) apply -f \
			https://github.com/kubernetes-sigs/metrics-server/releases/download/v0.8.0/components.yaml && \
		$(KUBECTL) --context kind-$(KIND_CLUSTER) -n kube-system patch deployment metrics-server \
			--type=json -p '[{"op":"add","path":"/spec/template/spec/containers/0/args/-","value":"--kubelet-insecure-tls"}]'; \
	}
	@$(KUBECTL) --context kind-$(KIND_CLUSTER) -n kube-system rollout status \
		deployment/metrics-server --timeout=120s

.PHONY: test-e2e
test-e2e: setup-test-e2e manifests generate fmt vet ## Run the e2e tests. Expected an isolated environment using Kind.
	KIND=$(KIND) KIND_CLUSTER=$(KIND_CLUSTER) go test -tags=e2e ./test/e2e/ -v -ginkgo.v -ginkgo.fail-on-empty -timeout=30m
	$(MAKE) cleanup-test-e2e

.PHONY: test-e2e-split
test-e2e-split: manifests generate fmt vet ## Run the split-plane e2e tests. Kind is created/cleaned by the suite.
	go test -tags=e2e_split ./test/e2e/ -v -ginkgo.v -ginkgo.fail-on-empty -timeout=60m

.PHONY: cleanup-test-e2e
cleanup-test-e2e: ## Tear down the Kind cluster used for e2e tests
	@$(KIND) delete cluster --name $(KIND_CLUSTER)

##@ Local perf / profiling (kind)
## The perf stack lives in Taskfile tasks: task perf:up|token|load|profile|metrics|status|down

.PHONY: lint
lint: golangci-lint ## Run golangci-lint linter
	"$(GOLANGCI_LINT)" run
	@# The Terraform provider is a module of its own; golangci-lint checks a module only from inside it.
	cd terraform/provider && "$(GOLANGCI_LINT)" run --config "$(CURDIR)/.golangci.yml"

.PHONY: lint-fix
lint-fix: golangci-lint ## Run golangci-lint linter and perform fixes
	"$(GOLANGCI_LINT)" run --fix

.PHONY: lint-config
lint-config: golangci-lint ## Verify golangci-lint linter configuration
	"$(GOLANGCI_LINT)" config verify

##@ Build

.PHONY: build-mcp-ui
build-mcp-ui: ## Build the standalone MCP application console for embedding.
	cd internal/api/mcp/ui && npm ci && npm run build

.PHONY: build-ui
build-ui: build-mcp-ui ## Build the Next.js UI and copy static assets into the Go embed directory.
	cd ui && npm ci && npm run build
	rm -rf internal/api/uistatic/*
	cp -r ui/out/* internal/api/uistatic/

.PHONY: build
build: manifests generate fmt vet ## Build manager binary.
	go build -o bin/manager cmd/main.go

.PHONY: build-cli
build-cli: fmt vet ## Build the paprika CLI binary.
	go build -o bin/paprika ./cmd/paprika/...

.PHONY: build-with-ui
build-with-ui: build-ui build ## Build UI then build manager with embedded static assets.

.PHONY: run
run: manifests generate fmt vet ## Run a controller from your host.
	go run ./cmd/main.go

# If you wish to build the manager image targeting other platforms you can use the --platform flag.
# (i.e. docker build --platform linux/arm64). However, you must enable docker buildKit for it.
# More info: https://docs.docker.com/develop/develop-images/build_enhancements/
.PHONY: docker-build
docker-build: ## Build docker image with the manager.
	go run ./hack/validate-image-ref.go
	$(CONTAINER_TOOL) build -t "$${IMG}" \
	  --build-arg VERSION="$$(git describe --tags --always --dirty 2>/dev/null || echo dev)" \
	  --build-arg GIT_COMMIT="$$(git rev-parse HEAD 2>/dev/null || echo none)" \
	  --build-arg BUILD_DATE="$$(date -u +%Y-%m-%dT%H:%M:%SZ)" .

.PHONY: docker-push
docker-push: ## Push docker image with the manager.
	$(CONTAINER_TOOL) push ${IMG}

.PHONY: docker-build-fast
docker-build-fast: ## Build Go-only docker image (skips UI, uses cache mounts).
	$(CONTAINER_TOOL) buildx build -f Dockerfile.fast --platform linux/amd64 -t "$${IMG}" \
	  --build-arg VERSION="$$(git describe --tags --always --dirty 2>/dev/null || echo dev)" \
	  --build-arg GIT_COMMIT="$$(git rev-parse HEAD 2>/dev/null || echo none)" \
	  --build-arg BUILD_DATE="$$(date -u +%Y-%m-%dT%H:%M:%SZ)" --push .

# ko settings — fast native Go cross-compilation (no QEMU emulation)
# ko 0.19: the image repo is KO_DOCKER_REPO (no --image-repo flag), base
# import paths are the default (no --base-import-paths flag), and `ko build
# --dockerfile` was removed — ko-build-full wraps a --local ko image instead.
KO ?= ko
KO_PLATFORM ?= linux/amd64
KO_REPO ?= ttl.sh/paprika-amd64

.PHONY: ko-build-ui
ko-build-ui: build-ui ## Pre-build UI then compile Go binary with ko (native cross-compile).
	KO_DOCKER_REPO=$(KO_REPO) $(KO) build --platform=$(KO_PLATFORM) \
	  -t ko-$(shell git rev-parse --short HEAD) \
	  --local \
	  ./cmd

.PHONY: ko-push
ko-push: build-ui ## Build Go binary with ko and push directly to registry.
	KO_DOCKER_REPO=$(KO_REPO) $(KO) build --platform=$(KO_PLATFORM) \
	  -t ko-$(shell git rev-parse --short HEAD),ko-latest \
	  ./cmd

.PHONY: ko-build-full
ko-build-full: build-ui ## Build full image (UI + Go + helm + charts): ko binary, docker wrap.
	KO_DOCKER_REPO=$(KO_REPO) $(KO) build --platform=$(KO_PLATFORM) \
	  -t ko-full-$(shell git rev-parse --short HEAD) \
	  --local \
	  --image-refs=/tmp/paprika-ko-refs \
	  ./cmd
	$(CONTAINER_TOOL) buildx build -f Dockerfile.ko --platform $(KO_PLATFORM) \
	  --build-arg KO_IMAGE=$$(cat /tmp/paprika-ko-refs) \
	  -t $(KO_REPO):ko-full-$(shell git rev-parse --short HEAD) --push .

# PLATFORMS defines the target platforms for the manager image be built to provide support to multiple
# architectures. (i.e. make docker-buildx IMG=myregistry/mypoperator:0.0.1). To use this option you need to:
# - be able to use docker buildx. More info: https://docs.docker.com/build/buildx/
# - have enabled BuildKit. More info: https://docs.docker.com/develop/develop-images/build_enhancements/
# - be able to push the image to your registry (i.e. if you do not set a valid value via IMG=<myregistry/image:<tag>> then the export will fail)
# To adequately provide solutions that are compatible with multiple platforms, you should consider using this option.
PLATFORMS ?= linux/arm64,linux/amd64,linux/s390x,linux/ppc64le
.PHONY: docker-buildx
docker-buildx: ## Build and push docker image for the manager for cross-platform support
	# copy existing Dockerfile and insert --platform=${BUILDPLATFORM} into Dockerfile.cross, and preserve the original Dockerfile
	sed -e '1 s/\(^FROM\)/FROM --platform=\$$\{BUILDPLATFORM\}/; t' -e ' 1,// s//FROM --platform=\$$\{BUILDPLATFORM\}/' Dockerfile > Dockerfile.cross
	- $(CONTAINER_TOOL) buildx create --name paprika-builder
	$(CONTAINER_TOOL) buildx use paprika-builder
	- $(CONTAINER_TOOL) buildx build --push --platform=$(PLATFORMS) --tag ${IMG} -f Dockerfile.cross .
	- $(CONTAINER_TOOL) buildx rm paprika-builder
	rm Dockerfile.cross

.PHONY: build-installer
build-installer: manifests generate kustomize ## Generate a consolidated YAML with CRDs and deployment.
	mkdir -p dist
	cd config/manager && "$(KUSTOMIZE)" edit set image controller=${IMG}
	"$(KUSTOMIZE)" build config/default > dist/install.yaml

.PHONY: helm-generate
helm-generate: kustomize ## Generate Helm chart from Kustomize manifests.
	@echo "Backing up custom Helm values..."
	@if [ -f $(HELM_OUTPUT_DIR)/chart/values.yaml ]; then \
	  cp $(HELM_OUTPUT_DIR)/chart/values.yaml /tmp/helm-values-backup.yaml; \
	fi
	kubebuilder edit --plugins=helm/v2-alpha --output-dir=$(HELM_OUTPUT_DIR) --force
	@echo "Restoring custom Helm values..."
	@if [ -f /tmp/helm-values-backup.yaml ]; then \
	  cp /tmp/helm-values-backup.yaml $(HELM_OUTPUT_DIR)/chart/values.yaml; \
	fi

##@ Deployment

ifndef ignore-not-found
  ignore-not-found = false
endif

.PHONY: install
install: manifests kustomize ## Install CRDs into the K8s cluster specified in ~/.kube/config.
	@out="$$( "$(KUSTOMIZE)" build config/crd 2>/dev/null || true )"; \
	if [ -n "$$out" ]; then echo "$$out" | "$(KUBECTL)" apply --server-side -f -; else echo "No CRDs to install; skipping."; fi

.PHONY: uninstall
uninstall: manifests kustomize ## Uninstall CRDs from the K8s cluster specified in ~/.kube/config. Call with ignore-not-found=true to ignore resource not found errors during deletion.
	@out="$$( "$(KUSTOMIZE)" build config/crd 2>/dev/null || true )"; \
	if [ -n "$$out" ]; then echo "$$out" | "$(KUBECTL)" delete --ignore-not-found=$(ignore-not-found) -f -; else echo "No CRDs to delete; skipping."; fi

.PHONY: deploy
deploy: manifests kustomize ## Deploy controller to the K8s cluster specified in ~/.kube/config.
	cd config/manager && "$(KUSTOMIZE)" edit set image controller=${IMG}
	"$(KUSTOMIZE)" build config/default | "$(KUBECTL)" apply --server-side -f -

.PHONY: undeploy
undeploy: kustomize ## Undeploy controller from the K8s cluster specified in ~/.kube/config. Call with ignore-not-found=true to ignore resource not found errors during deletion.
	"$(KUSTOMIZE)" build config/default | "$(KUBECTL)" delete --ignore-not-found=$(ignore-not-found) -f -

##@ Dependencies

## Location to install dependencies to
LOCALBIN ?= $(shell pwd)/bin
$(LOCALBIN):
	mkdir -p "$(LOCALBIN)"

## Tool Binaries
KUBECTL ?= kubectl
KIND ?= kind
KUSTOMIZE ?= $(LOCALBIN)/kustomize
CONTROLLER_GEN ?= $(LOCALBIN)/controller-gen
ENVTEST ?= $(LOCALBIN)/setup-envtest
GOLANGCI_LINT = $(LOCALBIN)/golangci-lint
MOCKGEN ?= $(LOCALBIN)/mockgen

## Tool Versions
KUSTOMIZE_VERSION ?= v5.8.1
CONTROLLER_TOOLS_VERSION ?= v0.20.1

#ENVTEST_VERSION is the version of controller-runtime release branch to fetch the envtest setup script (i.e. release-0.20)
ENVTEST_VERSION ?= $(shell v='$(call gomodver,sigs.k8s.io/controller-runtime)'; \
  [ -n "$$v" ] || { echo "Set ENVTEST_VERSION manually (controller-runtime replace has no tag)" >&2; exit 1; }; \
  printf '%s\n' "$$v" | sed -E 's/^v?([0-9]+)\.([0-9]+).*/release-\1.\2/')

#ENVTEST_K8S_VERSION is the version of Kubernetes to use for setting up ENVTEST binaries (i.e. 1.31)
ENVTEST_K8S_VERSION ?= $(shell v='$(call gomodver,k8s.io/api)'; \
  [ -n "$$v" ] || { echo "Set ENVTEST_K8S_VERSION manually (k8s.io/api replace has no tag)" >&2; exit 1; }; \
  printf '%s\n' "$$v" | sed -E 's/^v?[0-9]+\.([0-9]+).*/1.\1/')

GOLANGCI_LINT_VERSION ?= v2.15.0
MOCKGEN_VERSION ?= $(shell go list -m -f '{{.Version}}' go.uber.org/mock)

.PHONY: kustomize
kustomize: $(KUSTOMIZE) ## Download kustomize locally if necessary.
$(KUSTOMIZE): $(LOCALBIN)
	$(call go-install-tool,$(KUSTOMIZE),sigs.k8s.io/kustomize/kustomize/v5,$(KUSTOMIZE_VERSION))

.PHONY: mockgen
mockgen: $(MOCKGEN) ## Download mockgen locally if necessary.
$(MOCKGEN): $(LOCALBIN)
	$(call go-install-tool,$(MOCKGEN),go.uber.org/mock/mockgen,$(MOCKGEN_VERSION))

.PHONY: controller-gen
controller-gen: $(CONTROLLER_GEN) ## Download controller-gen locally if necessary.
$(CONTROLLER_GEN): $(LOCALBIN)
	$(call go-install-tool,$(CONTROLLER_GEN),sigs.k8s.io/controller-tools/cmd/controller-gen,$(CONTROLLER_TOOLS_VERSION))

.PHONY: setup-envtest
setup-envtest: envtest ## Download the binaries required for ENVTEST in the local bin directory.
	@echo "Setting up envtest binaries for Kubernetes version $(ENVTEST_K8S_VERSION)..."
	@"$(ENVTEST)" use $(ENVTEST_K8S_VERSION) --bin-dir "$(LOCALBIN)" -p path || { \
		echo "Error: Failed to set up envtest binaries for version $(ENVTEST_K8S_VERSION)."; \
		exit 1; \
	}

.PHONY: envtest
envtest: $(ENVTEST) ## Download setup-envtest locally if necessary.
$(ENVTEST): | $(LOCALBIN)
	$(call go-install-tool,$(ENVTEST),sigs.k8s.io/controller-runtime/tools/setup-envtest,$(ENVTEST_VERSION))

.PHONY: golangci-lint
golangci-lint: $(GOLANGCI_LINT) ## Download golangci-lint locally if necessary.
$(GOLANGCI_LINT): | $(LOCALBIN)
	$(call go-install-tool,$(GOLANGCI_LINT),github.com/golangci/golangci-lint/v2/cmd/golangci-lint,$(GOLANGCI_LINT_VERSION))
	@test -f .custom-gcl.yml && { \
		echo "Building custom golangci-lint with plugins..." && \
		$(GOLANGCI_LINT) custom --destination $(LOCALBIN) --name golangci-lint-custom && \
		mv -f $(LOCALBIN)/golangci-lint-custom $(GOLANGCI_LINT); \
	} || true

##@ Tools

.PHONY: tools
tools: kustomize controller-gen envtest golangci-lint mockgen goreleaser ## Install all local development binaries.

# go-install-tool will 'go install' any package with custom target and name of binary, if it doesn't exist
# $1 - target path with name of binary
# $2 - package url which can be installed
# $3 - specific version of package
define go-install-tool
@[ -f "$(1)-$(3)" ] && [ "$$(readlink -- "$(1)" 2>/dev/null)" = "$(1)-$(3)" ] || { \
set -e; \
package=$(2)@$(3) ;\
echo "Downloading $${package}" ;\
rm -f "$(1)" ;\
GOBIN="$(LOCALBIN)" go install $${package} ;\
mv "$(LOCALBIN)/$$(basename "$(1)")" "$(1)-$(3)" ;\
} ;\
ln -sf "$$(realpath "$(1)-$(3)")" "$(1)"
endef

define gomodver
$(shell go list -m -f '{{if .Replace}}{{.Replace.Version}}{{else}}{{.Version}}{{end}}' $(1) 2>/dev/null)
endef

##@ Helm Deployment

## Helm binary to use for deploying the chart
HELM ?= helm
## Namespace to deploy the Helm release
HELM_NAMESPACE ?= paprika-system
## Name of the Helm release
HELM_RELEASE ?= paprika
## Path to the Helm chart directory
HELM_CHART_DIR ?= charts/chart
## Additional arguments to pass to helm commands
HELM_EXTRA_ARGS ?=

.PHONY: install-helm
install-helm: ## Install the latest version of Helm.
	@command -v $(HELM) >/dev/null 2>&1 || { \
		echo "Installing Helm..." && \
		curl -fsSL https://raw.githubusercontent.com/helm/helm/main/scripts/get-helm-4 | bash; \
	}

.PHONY: helm-deploy
helm-deploy: install-helm ## Deploy manager to the K8s cluster via Helm. Specify an image with IMG.
	$(HELM) upgrade --install $(HELM_RELEASE) $(HELM_CHART_DIR) \
		--namespace $(HELM_NAMESPACE) \
		--create-namespace \
		--set manager.image.repository=$${IMG%:*} \
		--set manager.image.tag=$${IMG##*:} \
		--wait \
		--timeout 5m \
		$(HELM_EXTRA_ARGS)

.PHONY: helm-uninstall
helm-uninstall: ## Uninstall the Helm release from the K8s cluster.
	$(HELM) uninstall $(HELM_RELEASE) --namespace $(HELM_NAMESPACE)

.PHONY: helm-status
helm-status: ## Show Helm release status.
	$(HELM) status $(HELM_RELEASE) --namespace $(HELM_NAMESPACE)

.PHONY: helm-history
helm-history: ## Show Helm release history.
	$(HELM) history $(HELM_RELEASE) --namespace $(HELM_NAMESPACE)

.PHONY: helm-rollback
helm-rollback: ## Rollback to previous Helm release.
	$(HELM) rollback $(HELM_RELEASE) --namespace $(HELM_NAMESPACE)

##@ Omega HA Cluster (Vultr VKE with GitHub Actions OIDC)

OMEGA_TERRAFORM_DIR ?= terraform
OMEGA_KUBECONFIG ?= $(OMEGA_TERRAFORM_DIR)/omega-ha.kubeconfig

.PHONY: omega-apply
omega-apply: ## Provision or update the omega VKE cluster via Terraform.
	@echo "Running Terraform apply for omega cluster..."
	@source .env 2>/dev/null; \
	 TF_VAR_github_token=$${GH_TOKEN:-$$(gh auth token)} \
	 terraform -chdir=$(OMEGA_TERRAFORM_DIR) apply -auto-approve

.PHONY: omega-plan
omega-plan: ## Show Terraform plan for the omega cluster.
	@source .env 2>/dev/null; \
	 TF_VAR_github_token=$${GH_TOKEN:-$$(gh auth token)} \
	 terraform -chdir=$(OMEGA_TERRAFORM_DIR) plan

.PHONY: omega-nodes
omega-nodes: ## List omega-ha nodes with the selected kubeconfig.
	kubectl --kubeconfig="$(OMEGA_KUBECONFIG)" get nodes -o wide

.PHONY: omega-ci-vars
omega-ci-vars: ## Sync non-secret VKE endpoint/CA/OIDC audience into GitHub Actions variables.
	@set -eu; \
	endpoint=$$(kubectl --kubeconfig="$(OMEGA_KUBECONFIG)" config view --minify -o jsonpath='{.clusters[0].cluster.server}'); \
	ca=$$(kubectl --kubeconfig="$(OMEGA_KUBECONFIG)" config view --minify --raw -o jsonpath='{.clusters[0].cluster.certificate-authority-data}'); \
	state_dir=$$(cd "$(OMEGA_TERRAFORM_DIR)" && pwd); \
	output_dir=$$(mktemp -d); \
	trap 'rmdir "$$output_dir"' 0; \
	audience=$$(terraform -chdir="$$output_dir" output -no-color -state="$$state_dir/terraform.tfstate" -raw github_actions_oidc_audience); \
	if [ -z "$$endpoint" ] || [ -z "$$ca" ] || [ -z "$$audience" ]; then \
	  printf '%s\n' 'Missing the VKE endpoint, CA, or OIDC audience.' >&2; exit 1; \
	fi; \
	gh variable set VKE_CLUSTER_ENDPOINT --body "$$endpoint"; \
	gh variable set VKE_CLUSTER_CA_B64 --body "$$ca"; \
	gh variable set VKE_K8S_OIDC_AUDIENCE --body "$$audience"; \
	gh variable set VKE_TOKEN_EXCHANGE_URL --body "https://paprika.benebsworth.com/auth/github-actions/token"; \
	echo "Updated GitHub Actions VKE_CLUSTER_ENDPOINT, VKE_CLUSTER_CA_B64, VKE_K8S_OIDC_AUDIENCE, and VKE_TOKEN_EXCHANGE_URL variables."

##@ E2E Testing

.PHONY: e2e-up
e2e-up: ## Provision VKE cluster and deploy Paprika chart
	./hack/e2e-vultr.sh up

.PHONY: e2e-test
e2e-test: ## Run health checks against running cluster
	./hack/e2e-vultr.sh test

.PHONY: e2e-down
e2e-down: ## Tear down cluster and chart
	./hack/e2e-vultr.sh down

.PHONY: e2e-ci
e2e-ci: ## Full E2E pipeline: up -> test -> down
	./hack/e2e-vultr.sh ci

##@ Kind Split-Plane

KIND_CLUSTER_SPLIT ?= paprika-split

.PHONY: kind-split-up
kind-split-up: ## Start split-plane dev env: Kind cluster + operator + local cloud-run binary.
	./hack/kind-split.sh up

.PHONY: kind-split-down
kind-split-down: ## Tear down split-plane dev env.
	./hack/kind-split.sh down

.PHONY: kind-split-restart
kind-split-restart: ## Rebuild and restart the local cloud-run binary (no Kind rebuild).
	./hack/kind-split.sh restart

##@ Cloud Run

CLOUD_RUN_IMAGE ?= gcr.io/rosy-clover-477102-t5/paprika-cloud-run:latest
CLOUD_RUN_SERVICE ?= paprika-cloud-run
CLOUD_RUN_REGION ?= australia-southeast2
CLOUD_RUN_K8S_API ?= https://$(shell gcloud container clusters list --format='value(endpoint)' --filter='name:paprika-cluster' --region=$(CLOUD_RUN_REGION) 2>/dev/null)

.PHONY: build-cloud-run-ui
build-cloud-run-ui: build-ui ## Build UI for the Cloud Run image.

.PHONY: docker-build-cloudrun
docker-build-cloudrun: build-cloud-run-ui ## Build paprik Cloud Run docker image.
	$(CONTAINER_TOOL) build -t $(CLOUD_RUN_IMAGE) -f Dockerfile.cloudrun .

.PHONY: docker-push-cloudrun
docker-push-cloudrun: ## Push the Cloud Run docker image.
	$(CONTAINER_TOOL) push $(CLOUD_RUN_IMAGE)

.PHONY: cloud-run-deploy
cloud-run-deploy: docker-push-cloudrun ## Deploy to Cloud Run.
	gcloud run deploy $(CLOUD_RUN_SERVICE) \
		--image=$(CLOUD_RUN_IMAGE) \
		--region=$(CLOUD_RUN_REGION) \
		--allow-unauthenticated \
		--set-env-vars="PAPRIKA_REPO_SERVER_ADDR=$(PAPRIKA_REPO_SERVER_ADDR)" \
		$(if $(CLOUD_RUN_K8S_API),--set-env-vars="KUBERNETES_SERVICE_HOST=$(CLOUD_RUN_K8S_API)") \
		--concurrency=80 \
		--cpu=2 \
		--memory=512Mi \
		--min-instances=0 \
		--max-instances=10 \
		--timeout=300s \
		--service-account=paprika-cloud-run@rosy-clover-477102-t5.iam.gserviceaccount.com

##@ Release

GORELEASER ?= $(LOCALBIN)/goreleaser
GORELEASER_VERSION ?= v2.16.0

.PHONY: goreleaser
goreleaser: $(GORELEASER) ## Download goreleaser locally if necessary.
$(GORELEASER): $(LOCALBIN)
	$(call go-install-tool,$(GORELEASER),github.com/goreleaser/goreleaser/v2,$(GORELEASER_VERSION))

.PHONY: release-dry-run
release-dry-run: goreleaser ## Run goreleaser in dry-run mode (simulate a release).
	"$(GORELEASER)" release --snapshot --clean

.PHONY: release
release: goreleaser ## Run goreleaser (requires a git tag).
	"$(GORELEASER)" release --clean

.PHONY: build-vke-profiler test-vke-profiler
build-vke-profiler:
	mkdir -p bin
	go build -o bin/vke-profiler ./cmd/vke-profiler

test-vke-profiler:
	go test -race ./internal/vkeprofile ./cmd/vke-profiler

CHART_VERSION ?= $(shell grep '^version:' charts/chart/Chart.yaml | awk '{print $$2}')
CHART_REGISTRY ?= oci://ghcr.io/paprikacd/charts

.PHONY: helm-package
helm-package: ## Package and push the Helm chart to OCI registry.
	@echo "Packaging Helm chart $(CHART_VERSION)..."
	helm package charts/chart --destination .dist/ --version $(CHART_VERSION) --app-version $(CHART_VERSION)
	@echo "Pushing to $(CHART_REGISTRY)..."
	helm push .dist/paprika-$(CHART_VERSION).tgz $(CHART_REGISTRY)
