CLUSTER ?= lab
KUBECTL := kubectl --context kind-$(CLUSTER)
TASK    ?= triage-agent

-include ../lab-2/.env # API keys, not in Git
export GEMINI_API_KEY GITHUB_TOKEN

.DEFAULT_GOAL := help
.PHONY: help deploy task pod remember recall forget

help: ## Show this help
	@awk -F ':.*## ' '/^[a-z]+:.*## / {printf "%-8s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

deploy: ## Deploy the agent of lab 2 as a pod, with its memory in x-ray
	$(MAKE) -C ../lab-2 deploy
	@$(KUBECTL) -n xray get secret agent-triage -o jsonpath='{.data.token}' | base64 -d | \
		$(KUBECTL) -n triage create secret generic xray --from-file=token=/dev/stdin --dry-run=client -o yaml | $(KUBECTL) apply --server-side -f -
	$(KUBECTL) -n triage patch deployment triage-agent --patch-file agent-xray.yaml
	$(KUBECTL) -n triage rollout status deployment/triage-agent --timeout 5m

task: ## Run the agent as an AX task instead of the pod
	$(MAKE) -C ../platform registry
	$(MAKE) -C ../lab-2 build
	@CLUSTER=$(CLUSTER) sh task.sh $(TASK)

pod: ## Suspend the task and run the agent as a pod again
	$(HOME)/.ax/bin/ax --context kind-$(CLUSTER) suspend task $(TASK)
	$(KUBECTL) -n triage scale deployment triage-agent --replicas 1

# Calls a memory tool of x-ray as the agent.
memory = $(KUBECTL) -n xray get secret agent-triage -o jsonpath='{.data.token}' | base64 -d | sh ../platform/xray-mcp.sh t/triage
export TEXT QUERY QN

remember: ## Save a note: make remember TEXT="..."
	@$(memory) remember "$$(jq -cn '{text: env.TEXT, title: "Note from a person", ttl: "30d"}')"

recall: ## Search the memory, or show the newest notes: make recall [QUERY="..."]
	@$(memory) recall "$$(jq -cn '{query: env.QUERY, limit: 20}')"

forget: ## Delete a note: make forget QN="...", the qn that recall shows
	@$(memory) forget "$$(jq -cn '{qn: env.QN}')"
