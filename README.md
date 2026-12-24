# always-on-labs

An agent in Go that watches Kubernetes clusters, picks out the warnings that matter, and finds their cause. It suggests fixes but never changes the cluster.

All labs build on this one agent.

## What is in here

| Folder | Content |
|---|---|
| [platform](platform/README.md) | The local cluster and what runs on it. Start here to run the agent |
| [agent](agent/README.md) | The agent: code, manifests, settings and limits |
| [lab-2](lab-2/README.md), [lab-4](lab-4/README.md), [lab-5](lab-5/README.md) | How to run and check what each lab asks for |
| [docs](docs/adr/README.md) | Design decisions, and [next steps](docs/next-steps.md) |

## Lab 2: the agent

| Requirement | What was done |
|---|---|
| Set up an environment, and build an agent or start the ready one | Our own [agent](agent/README.md), on a [local cluster](platform/README.md) |
| Add the Kubernetes and GitHub MCP servers | Both run in the cluster, with read-only tools: [Kubernetes](agent/deploy/kubernetes-mcp.yaml), [GitHub](agent/deploy/github-mcp.yaml) |
| Find the correct image version of `atecontroller` | The agent found that `v1.0.2` was never released, and suggested `v1.0.1` or `v1.1.0`: [result and steps](lab-2/README.md#the-correct-image-version) |

## Memory with x-ray

| Requirement | What was done |
|---|---|
| Run x-ray on Codespaces or own infrastructure | It runs in our cluster: [settings](platform/xray.yaml) |
| Set up access in multi-tenant mode with two MCP calls | `tenant_create` and `agent_create`: [script](platform/xray-agent.sh) |
| Connect an agent to the memory with two parameters | `XRAY_MCP_URL` and `XRAY_TOKEN`: [manifest](agent/deploy/xray/agent.yaml) |
| Try remember, analyze and forget | All three work: [steps](lab-4/README.md#the-memory). The agent also saves and uses facts by itself |
| Compare with another memory tool, if one is in use | Does not apply: the agent had no memory before |

## Lab 4: the agent in a sandbox

| Requirement | What was done |
|---|---|
| Run in abox, with access to x-ray, Kubernetes and GitHub | The agent uses all three, from its pod and from a [sandbox](agent/deploy/ax/sandboxes/investigation.yaml). It runs in our own cluster instead of abox |
| Get to know AX and AX Studio | Both are installed and were [used](lab-4/README.md#the-sandboxes) |
| Start a sample sandbox | Started, inspected, suspended and resumed: [steps](lab-4/README.md#the-sandboxes) |
| Extra: the agent manages actors | It makes [a sandbox for each investigation](lab-4/README.md#the-sandboxes), suspends it after its job, and deletes old ones |
| Extra: the agent schedules tasks, such as "cluster report in 5 min" | Done [in lab 5](lab-5/README.md#run): "status in 5 minutes" in the chat, or on the page "Schedules" |
| Optional: codelab on Agent Substrate | Not part of this repo |

## Lab 5: workflows with Temporal

| Requirement | What was done |
|---|---|
| Try to reproduce the demo | Used as the reference for the [design](lab-5/README.md#the-course-demo), and not run. Ours runs on our own cluster |
| Implement any Temporal workflow, or "status in 5 minutes" | Both: [investigations and reflections](agent/internal/durable/durable.go) that go on after a restart, and a [status in or every X minutes](agent/internal/durable/schedule.go), all visible on a page: [steps](lab-5/README.md#run) |
| Choose the workflows that suit our tasks best | [Compared with those of the demo](docs/adr/0012-lab-5-temporal-workflows.md#which-workflows-and-why) |
