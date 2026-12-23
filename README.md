# always-on-labs

An agent in Go that watches Kubernetes clusters, picks out the warnings that matter, and finds their cause. It suggests fixes but never changes the cluster.

All labs build on this one agent.

## What is in here

| Folder | Content |
|---|---|
| [platform](platform/README.md) | The local cluster and what runs on it. Start here to run the agent |
| [lab-2](lab-2/README.md) | The agent: all its code, and how to run it |
| [lab-4](lab-4/README.md) | The agent with a memory in x-ray, and in sandboxes on AX |
| [docs](docs/adr/README.md) | Design decisions, and [next steps](docs/next-steps.md) |

## Lab 2: the agent

| Requirement | What was done |
|---|---|
| Set up an environment, and build an agent or start the ready one | Our own [agent](lab-2/README.md), on a [local cluster](platform/README.md) |
| Add the Kubernetes and GitHub MCP servers | Both run in the cluster, with read-only tools: [Kubernetes](lab-2/deploy/kubernetes-mcp.yaml), [GitHub](lab-2/deploy/github-mcp.yaml) |
| Find the correct image version of `atecontroller` | The agent found that `v1.0.2` was never released, and suggested `v1.0.1` or `v1.1.0`: [result and steps](lab-2/README.md#the-lab-task-find-the-correct-image-version) |

## Memory with x-ray

| Requirement | What was done |
|---|---|
| Run x-ray on Codespaces or own infrastructure | It runs in our cluster: [settings](platform/xray.yaml) |
| Set up access in multi-tenant mode with two MCP calls | `tenant_create` and `agent_create`: [script](platform/xray-agent.sh) |
| Connect an agent to the memory with two parameters | `XRAY_MCP_URL` and `XRAY_TOKEN`: [manifest](lab-4/agent-xray.yaml) |
| Try remember, analyze and forget | All three work: [steps](lab-4/README.md#remember-analyze-forget). The agent also saves and uses facts by itself |
| Compare with another memory tool, if one is in use | Does not apply: the agent had no memory before |

## Lab 4: the agent in a sandbox

| Requirement | What was done |
|---|---|
| Run in abox, with access to x-ray, Kubernetes and GitHub | The agent uses all three, from its pod and from a [sandbox](lab-4/task.yaml). It runs in our own cluster instead of abox |
| Get to know AX and AX Studio | Both are installed and were [used](lab-4/README.md#2-a-sample-sandbox-in-ax) |
| Start a sample sandbox | Started, inspected, suspended and resumed: [steps](lab-4/README.md#2-a-sample-sandbox-in-ax) |
| Extra: the agent manages actors | It wakes [two AX tasks](lab-4/README.md#3-the-reasoner-as-ax-tasks-that-sleep) when there is work, and suspends them after a minute without |
| Extra: the agent schedules tasks, such as "cluster report in 5 min" | Not done. It only writes a health summary at a fixed interval |
| Optional: codelab on Agent Substrate | Not part of this repo |

## Lab 5: workflows with Temporal

Not done yet.
