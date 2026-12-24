# 8. Read-only MCP tools and no secrets in Git

- Status: Accepted
- Date: 2026-12-22, changed on 2026-12-24

## Context

The agent runs unattended, and a model picks its tool calls while reading untrusted text such as event messages, logs and GitHub content.

## Decision

- All MCP tools that reach something outside of the agent are read-only, for investigations, reflections and the chat alike. Only our own chat also gets two tools that add and cancel a schedule ([ADR 12](0012-lab-5-temporal-workflows.md)).
- Kubernetes tools come from [kubernetes-mcp-server](https://github.com/containers/kubernetes-mcp-server), which runs as its own Deployment, so that its permissions are separate from those of the agent. The agent connects to it by URL (`--k8s-mcp-url`). Code, not the model, picks the cluster of each call.
- GitHub tools come from the official [github-mcp-server](https://github.com/github/github-mcp-server), also its own Deployment (`--github-mcp-url`), limited to six tools that search repositories and read releases, tags and files. In HTTP mode it holds no token, so the agent sends one with each request. The model never sees it.
- Tempo and x-ray have MCP servers of their own. The agent only offers those of their tools that count requests ([ADR 15](0015-traces-for-investigations.md)) and search the memory ([ADR 20](0020-memory-in-x-ray.md)).
- The agent and the Kubernetes MCP server have separate accounts. Both can only read: the built-in role `view`, which excludes Secrets, and nodes; the agent's also events. It needs them to look up what a warning is about ([ADR 20](0020-memory-in-x-ray.md)).
- The agent is an MCP server too, at `/mcp`, so that other agents can read its issues. Its read-only tools are `get_issues`, `get_events`, `get_health`, `get_usage`, `get_version`, `get_services` and `get_dependencies`. It answers only on localhost like the web page, and costs no model calls. The last two read the measured service map ([ADR 14](0014-service-map.md)).
- The Kubernetes MCP server has no authentication. So NetworkPolicies let only the gateway of the agent connect to our MCP servers, and only the agent and its sandboxes enter that gateway ([ADR 13](0013-platform.md)).
- No secrets in Git.

## Consequences

- In a sandbox on AX, the reasoner does not even have the API keys: a gateway adds them to its requests ([ADR 11](0011-lab-4-in-cluster-and-ax.md)).
- The agent diagnoses and reports; it never fixes, restarts or comments.
- Read-only is enforced twice: in the MCP servers' own read-only mode, and in the credentials (read-only RBAC without access to Secrets, a read-only GitHub token).
- Read-only does not mean harmless: whatever the tools read is sent to the model provider, and what the model searches for is sent to GitHub.
- From lab 4 the agent's own code writes facts about issues to x-ray ([ADR 20](0020-memory-in-x-ray.md)). The models do not get x-ray's write tools.
- The MCP servers can be upgraded, restarted or shared without touching the agent. While the one for Kubernetes is down, investigations fail and are retried. Without GitHub, for example after the token expired, they continue and the finding shows that the GitHub tools were missing.
- One Kubernetes MCP server serves all watched clusters, so both read the same kubeconfig.
- The [README of the agent](../../agent/README.md#run) says which keys it needs. Manifests refer to them by name only.
- The reflection loop has tools that change the agent's own memory. They are not MCP tools, nobody else can call them, and our code checks each change ([ADR 6](0006-two-stage-model-pipeline.md#reflection-loop)).
- Making, suspending and deleting sandboxes is not read-only. Only the watcher's code does it, and no model has a tool for it ([ADR 11](0011-lab-4-in-cluster-and-ax.md)).
