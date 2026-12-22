CLUSTER ?= lab
KUBECTL := kubectl --context kind-$(CLUSTER)
HELM    := helm --kube-context kind-$(CLUSTER) upgrade --install

.DEFAULT_GOAL := help
.PHONY: help all tools up cache gateway deploy shop status stop start down

help: ## Show this help
	@awk -F ':.*## ' '/^[a-z]+:.*## / {printf "%-8s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

all: up gateway deploy shop ## Create the cluster and everything in it

tools: ## Install kind, kubectl, Helm, Docker CLI and colima (Homebrew)
	brew install kind kubernetes-cli helm docker colima

up: ## Start Docker (colima) if needed and create the cluster
	docker info >/dev/null 2>&1 || colima start --cpu 6 --memory 12
	docker run --rm --privileged alpine:3.22 sysctl -q -w fs.inotify.max_user_instances=1024 # several nodes need more than the default
	kind get clusters | grep -qx $(CLUSTER) || kind create cluster --name $(CLUSTER) --config kind.yaml --wait 2m
	$(MAKE) cache REGISTRY=docker.io URL=https://registry-1.docker.io
	$(MAKE) cache REGISTRY=ghcr.io URL=https://ghcr.io
	$(MAKE) cache REGISTRY=cr.agentgateway.dev URL=https://cr.agentgateway.dev
	$(MAKE) cache REGISTRY=registry.k8s.io URL=https://registry.k8s.io

cache: # Used by up: keeps the images of one registry outside the cluster
	docker start cache-$(REGISTRY) 2>/dev/null || docker run -d --name cache-$(REGISTRY) --network kind --restart unless-stopped \
		-v cache-$(REGISTRY):/var/lib/registry -e REGISTRY_PROXY_REMOTEURL=$(URL) -e REGISTRY_PROXY_TTL=0 \
		-e OTEL_TRACES_EXPORTER=none registry:3.1.5

gateway: ## Deploy agentgateway
	$(KUBECTL) apply --server-side -f https://github.com/kubernetes-sigs/gateway-api/releases/download/v1.6.2/experimental-install.yaml # agentgateway needs the experimental ones
	$(HELM) agentgateway-crds oci://cr.agentgateway.dev/charts/agentgateway-crds --version 1.8.1 -n agentgateway-system --create-namespace
	$(HELM) agentgateway oci://cr.agentgateway.dev/charts/agentgateway --version 1.8.1 -n agentgateway-system --wait
	$(KUBECTL) create namespace monitoring --dry-run=client -o yaml | $(KUBECTL) apply -f -
	$(KUBECTL) create namespace shop --dry-run=client -o yaml | $(KUBECTL) apply -f -
	$(KUBECTL) apply -f gateway.yaml
	$(KUBECTL) -n agentgateway-system wait gateway/web --for condition=Programmed --timeout 5m

deploy: ## Deploy metrics-server, Beyla, VictoriaMetrics, Tempo, Grafana and Phoenix
	$(HELM) metrics-server metrics-server --version 3.14.0 --repo https://kubernetes-sigs.github.io/metrics-server/ -n kube-system \
		--set 'args={--kubelet-insecure-tls}' --set resources.requests.cpu=50m --set resources.requests.memory=64Mi # kind signs the certificates of its nodes itself
	sed 's/kind-lab/kind-$(CLUSTER)/' monitoring/*.yaml | $(KUBECTL) apply -f - # beyla.yaml is first and has the namespace
	$(KUBECTL) -n monitoring rollout status daemonset/beyla --timeout 5m
	$(KUBECTL) -n monitoring wait deployment --all --for condition=Available --timeout 5m

shop: ## Deploy the demo shop
	$(HELM) shop opentelemetry-demo --version 0.43.1 \
		--repo https://open-telemetry.github.io/opentelemetry-helm-charts \
		-n shop -f shop.yaml --wait --timeout 10m

status: ## Show the nodes and pods
	$(KUBECTL) get nodes
	$(KUBECTL) get pods -A -o wide

stop: ## Pause the cluster and keep everything
	docker stop $$(kind get nodes --name $(CLUSTER))

start: ## Continue a paused cluster
	docker start $$(kind get nodes --name $(CLUSTER))

down: ## Delete the cluster but keep the downloaded images
	kind delete cluster --name $(CLUSTER)
