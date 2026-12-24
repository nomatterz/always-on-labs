CLUSTER ?= lab
CONTEXT := kind-$(CLUSTER)
KUBECTL := kubectl --context $(CONTEXT) -n triage
KCFG    := agent.kubeconfig

-include .env # API keys, not in Git
export
export GITHUB_TOKEN TEXT QUERY QN # also if they are not set

.DEFAULT_GOAL := help
.PHONY: help build base remembering deploy memory watcher durable full ui logs run break substrate fix remember recall forget test

help: ## Show this help
	@awk -F ':.*## ' '/^[a-z]+:.*## / {printf "%-11s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

build: ## Build the image of the agent; for ARM and Intel: make build PLATFORMS=linux/arm64,linux/amd64
	docker buildx build --provenance=false $(if $(PLATFORMS),--platform $(PLATFORMS)) -t triage-agent:dev .
	docker image prune -f --filter label=app=triage-agent

# TEMPORAL=1 lets the agent keep its steps in Temporal, and schedule a status.
TEMPORAL_ADDRESS := $(if $(TEMPORAL),temporal.agentgateway-system.svc.cluster.local:80)

base: build # Everything but the agent itself, which stops, and forgets how it was deployed before
	kind load docker-image triage-agent:dev --name $(CLUSTER)
	sed 's/kind-lab/$(CONTEXT)/; s/replicas: 1 /replicas: 0 /' deploy/*.yaml | $(KUBECTL) apply -f -
	@$(KUBECTL) create secret generic triage-agent --from-env-file .env --dry-run=client -o yaml | $(KUBECTL) apply --server-side -f -
	$(KUBECTL) set env deployment/triage-agent MODE=full TEMPORAL_ADDRESS=$(TEMPORAL_ADDRESS) AX_SERVER- AX_TEMPLATES- JOBS_TOKEN- REFLECTION_INTERVAL- GITHUB_TOKEN- XRAY_MCP_URL- XRAY_TOKEN-
	$(KUBECTL) rollout restart deployment kubernetes-mcp github-mcp
	$(KUBECTL) rollout status deployment/kubernetes-mcp --timeout 5m
	$(KUBECTL) rollout status deployment/github-mcp --timeout 5m

remembering: base # Also its memory in x-ray
	@kubectl --context $(CONTEXT) -n xray get secret agent-triage -o jsonpath='{.data.token}' | base64 -d | \
		$(KUBECTL) create secret generic xray --from-file=token=/dev/stdin --dry-run=client -o yaml | $(KUBECTL) apply --server-side -f -
	$(KUBECTL) patch deployment triage-agent --patch-file deploy/xray/agent.yaml

define start
	$(KUBECTL) scale deployment/triage-agent --replicas 1
	$(KUBECTL) rollout status deployment/triage-agent --timeout 5m
endef

deploy: base ## Build the agent and deploy it with the MCP servers, everything in one pod; needs .env
	$(start)

memory: remembering ## Also with its memory in x-ray
	$(start)

full: memory ## The same as make memory; with TEMPORAL=1 also in Temporal

watcher: remembering ## With its memory, and a sandbox for each investigation; with TEMPORAL=1 also in Temporal
	$(MAKE) -C ../platform registry
	@CLUSTER=$(CLUSTER) sh deploy/ax/task.sh
	$(start)

durable: ## The same as make watcher TEMPORAL=1
	$(MAKE) watcher TEMPORAL=1

ui: ## Open the web page of the deployed agent
	open http://triage.localhost

logs: ## Follow the logs of the deployed agent
	$(KUBECTL) logs -f deployment/triage-agent

run: ## Run the agent on this Mac instead, e.g. make run ARGS="--log-level debug"
	$(KUBECTL) scale deployment/triage-agent --replicas 0
	sh deploy/kubeconfig.sh $(CONTEXT) $(KCFG)
	@$(KUBECTL) port-forward service/kubernetes-mcp 8091:8080 >/dev/null & k8s=$$!; \
	$(KUBECTL) port-forward service/github-mcp 8092:8082 >/dev/null & github=$$!; \
	kubectl --context $(CONTEXT) -n monitoring port-forward service/tempo 8093:3200 >/dev/null & \
	trap "kill $$k8s $$github $$! 2>/dev/null" EXIT; \
	OTEL_EXPORTER_OTLP_ENDPOINT=http://phoenix.localhost OTEL_SERVICE_NAME=triage-agent \
	OTEL_RESOURCE_ATTRIBUTES=openinference.project.name=triage-agent OTEL_INSTRUMENTATION_GENAI_CAPTURE_MESSAGE_CONTENT=SPAN_ONLY \
	go run ./cmd/agent --kubeconfig $(KCFG) --tempo-mcp-url http://localhost:8093/api/mcp --metrics-url http://metrics.localhost --ignore-services shop/otel-collector $(ARGS)

break: ## Create a pod that cannot start, which is investigated at once
	kubectl --context $(CONTEXT) run broken --image=example.invalid/nope

substrate: ## Deploy an atecontroller with a wrong image version, the task of lab 2
	kubectl --context $(CONTEXT) apply -f demo/atecontroller.yaml

fix: ## Delete what break and substrate created
	kubectl --context $(CONTEXT) delete --ignore-not-found pod/broken deployment/ate-controller

# Calls a memory tool of x-ray as the agent.
xray = kubectl --context $(CONTEXT) -n xray get secret agent-triage -o jsonpath='{.data.token}' | base64 -d | sh ../platform/xray-mcp.sh t/triage

remember: ## Save a note in the memory: make remember TEXT="..."
	@$(xray) remember "$$(jq -cn '{text: env.TEXT, title: "Note from a person", ttl: "30d"}')"

recall: ## Search the memory, or show the newest notes: make recall [QUERY="..."]
	@$(xray) recall "$$(jq -cn '{query: env.QUERY, limit: 20}')"

forget: ## Delete a note: make forget QN="...", the qn that recall shows
	@$(xray) forget "$$(jq -cn '{qn: env.QN}')"

test: ## Check formatting, imports and vet, and run the tests
	test -z "$$(gofmt -l .)"
	@if go list -f '{{.ImportPath}} {{.Imports}}' ./... | grep google.golang.org/adk | grep -v '/internal/reasoning '; then \
		echo "only internal/reasoning may import ADK"; exit 1; fi
	go vet ./...
	go test -race ./...
