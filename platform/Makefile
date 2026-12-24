CLUSTER ?= lab
KUBECTL := kubectl --context kind-$(CLUSTER)
HELM    := helm --kube-context kind-$(CLUSTER) upgrade --install
AX      := $(HOME)/.ax/bin

.DEFAULT_GOAL := help
.PHONY: help all tools axtools up cache registry gateway deploy xray ax temporal sample studio token certs map load flag shop pause resume status stop start down

help: ## Show this help
	@awk -F ':.*## ' '/^[a-z]+:.*## / {printf "%-8s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

all: up gateway deploy xray ax temporal shop ## Create the cluster and everything in it

tools: axtools ## Install kind, kubectl, Helm, Docker CLI with buildx, colima, Go and jq (Homebrew), ax and AX Studio
	brew install kind kubernetes-cli helm docker docker-buildx colima go jq
	mkdir -p $(HOME)/.docker/cli-plugins
	ln -sf $$(brew --prefix docker-buildx)/bin/docker-buildx $(HOME)/.docker/cli-plugins/docker-buildx # where the Docker CLI looks for it

axtools: # Used by tools: puts them into ~/.ax/bin
	sh axtools.sh v0.4.0 $(AX)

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

registry: # Used by make watcher of the agent: AX only runs images from a registry, and Substrate looks for those of localhost in kind-registry
	docker start kind-registry 2>/dev/null || docker run -d --name kind-registry --network kind --restart unless-stopped \
		-p 127.0.0.1:5001:5000 -v kind-registry:/var/lib/registry -e OTEL_TRACES_EXPORTER=none registry:3.1.5

gateway: ## Deploy agentgateway
	$(KUBECTL) apply --server-side -f https://github.com/kubernetes-sigs/gateway-api/releases/download/v1.6.2/experimental-install.yaml # agentgateway needs the experimental ones
	$(HELM) agentgateway-crds oci://cr.agentgateway.dev/charts/agentgateway-crds --version 1.8.1 -n agentgateway-system --create-namespace
	$(HELM) agentgateway oci://cr.agentgateway.dev/charts/agentgateway --version 1.8.1 -n agentgateway-system --wait
	for ns in monitoring shop triage xray temporal; do $(KUBECTL) create namespace $$ns --dry-run=client -o yaml | $(KUBECTL) apply -f -; done # for the routes
	$(KUBECTL) apply -f gateway.yaml -f agents-gateway.yaml
	$(KUBECTL) -n agentgateway-system wait gateway --all --for condition=Programmed --timeout 5m

deploy: ## Deploy metrics-server, Beyla, VictoriaMetrics, Tempo, Grafana and Phoenix
	$(HELM) metrics-server metrics-server --version 3.14.0 --repo https://kubernetes-sigs.github.io/metrics-server/ -n kube-system \
		--set 'args={--kubelet-insecure-tls}' --set resources.requests.cpu=50m --set resources.requests.memory=64Mi # kind signs the certificates of its nodes itself
	sed 's/kind-lab/kind-$(CLUSTER)/' monitoring/*.yaml | $(KUBECTL) apply -f - # beyla.yaml is first and has the namespace
	$(KUBECTL) -n monitoring rollout status daemonset/beyla --timeout 5m
	$(KUBECTL) -n monitoring wait deployment --all --for condition=Available --timeout 5m

xray: ## Deploy x-ray, the memory of the agent
	$(KUBECTL) create namespace xray --dry-run=client -o yaml | $(KUBECTL) apply -f -
	docker buildx build --provenance=false -t xray-embedder:v1 - < embedder.Dockerfile
	kind load docker-image xray-embedder:v1 --name $(CLUSTER)
	$(HELM) xray oci://ghcr.io/triageagent-dev/charts/xray --version 2.20.2 -n xray -f xray.yaml --wait --timeout 10m
	CLUSTER=$(CLUSTER) sh xray-agent.sh triage

ax: ## Deploy Agent Substrate and AX, which run tasks in sandboxes
	$(AX)/ax local start --name $(CLUSTER) --workers 2 # ax contains the version of Substrate that it needs
	$(KUBECTL) apply -f substrate-otel.yaml
	$(KUBECTL) -n otel-system delete deployment,service jaeger prometheus --ignore-not-found # we have Tempo and VictoriaMetrics
	$(KUBECTL) -n otel-system rollout restart deployment/opentelemetry-collector
	$(KUBECTL) -n otel-system rollout status deployment/opentelemetry-collector --timeout 2m

temporal: ## Deploy Temporal, which keeps workflows across restarts
	$(KUBECTL) apply -f temporal.yaml
	$(KUBECTL) -n temporal rollout status deployment/temporal --timeout 5m

sample: ## Start a sample sandbox in AX, look inside, and suspend it
	$(AX)/ax --context kind-$(CLUSTER) get task sample >/dev/null 2>&1 || $(AX)/ax --context kind-$(CLUSTER) apply -f sample.yaml
	$(AX)/ax --context kind-$(CLUSTER) resume task sample
	$(AX)/ax --context kind-$(CLUSTER) ssh sample -- sh -c 'uname -a; cat /workspace/hello.txt'
	$(AX)/ax --context kind-$(CLUSTER) suspend task sample
	$(AX)/ax --context kind-$(CLUSTER) get tasks

studio: ## Open AX Studio, the web page of AX, until Ctrl-C
	CLUSTER=$(CLUSTER) $(AX)/ax-studio --port 8088 --ax-bin $(CURDIR)/ax-studio-cli.sh

shop: ## Deploy the demo shop
	$(HELM) shop opentelemetry-demo --version 0.43.1 \
		--repo https://open-telemetry.github.io/opentelemetry-helm-charts \
		-n shop -f shop.yaml --wait --timeout 10m
	# For the flag failedReadinessProbe. The chart has no probe for cart, and only takes HTTP ones.
	$(KUBECTL) -n shop patch deployment cart -p '{"spec":{"template":{"spec":{"containers":[{"name":"cart","readinessProbe":{"grpc":{"port":8080}}}]}}}}'

flag: ## Break the demo shop on purpose: make flag FLAG=emailMemoryLeak VALUE=10000x, off again with VALUE=off
	@curl -sS --fail http://shop.localhost/feature/api/read | \
		jq --arg flag "$(FLAG)" --arg value "$(VALUE)" 'if .flags[$$flag].variants | has($$value) then {data: (.flags[$$flag].defaultVariant = $$value)} else error("no such flag or value") end' | \
		curl -sS --fail -o /dev/null -H 'Content-Type: application/json' -d @- http://shop.localhost/feature/api/write
	@curl -sS --fail http://shop.localhost/feature/api/read | jq -r '.flags["$(FLAG)"].defaultVariant'

load: ## Change the artificial traffic of the demo shop, 5 users until it restarts: make load USERS=20
	@curl -sS --fail -d user_count=$(USERS) -d spawn_rate=1 http://shop.localhost/loadgen/swarm | jq -r .message

token: ## Copy the agent's token for the page of x-ray to the clipboard
	@$(KUBECTL) -n xray get secret agent-triage -o jsonpath='{.data.token}' | base64 -d | pbcopy

certs: ## Renew the certificates of AX, which can expire while the Mac sleeps
	$(KUBECTL) -n ate-system rollout restart deployment/atenet-egress
	$(KUBECTL) -n ate-system rollout status deployment/atenet-egress --timeout 2m

map: ## Save the measured service map in x-ray
	CLUSTER=$(CLUSTER) sh xray-map.sh

pause: ## Stop the demo shop to free memory
	$(KUBECTL) -n shop scale deployment --all --replicas 0

resume: ## Start the demo shop again
	$(KUBECTL) -n shop scale deployment --all --replicas 1

status: ## Show the nodes and pods
	$(KUBECTL) get nodes
	$(KUBECTL) get pods -A -o wide

stop: ## Pause the cluster and keep everything
	docker stop $$(kind get nodes --name $(CLUSTER))

start: ## Continue a paused cluster
	docker start $$(kind get nodes --name $(CLUSTER))
	$(MAKE) ax # restarted nodes lose the kernel settings that the sandboxes need

down: ## Delete the cluster but keep the downloaded images
	kind delete cluster --name $(CLUSTER)
