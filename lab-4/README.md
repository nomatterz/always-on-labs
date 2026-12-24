# Lab 4: a memory, and sandboxes

Two labs in one: the memory with x-ray, and AX with Agent Substrate.

![Lab 4 added the namespaces xray, ax-system, ate-system and ate-workers](../docs/images/lab-4.svg)

## What we added

| What | How | What it brings |
|---|---|---|
| Facts in x-ray | Code looks up what is wrong and what changed, and saves it. It never saves what a model concluded | An investigation starts with these facts and earlier problems, and can search for more over the MCP server of x-ray. A wrong conclusion cannot mislead the next one |
| Reflection looks after the memory | It looks back at all past problems, turns them into patterns, such as "fails after each wrong image", and drops old facts. Code checks each change | The memory stays short and useful, and the next investigation learns from the past ones |
| A sandbox for each sub-agent | For each investigation and each reflection, the watcher starts a ReAct agent in a new sandbox in AX, and suspends it after its one job | Each starts clean, and 3 investigations run at the same time |
| Keys outside of the sandbox | The gateway of AX adds them to the requests | An agent that reads text from logs cannot leak them |

### The memory

![Facts and the service map are saved in x-ray and given to later investigations; the reflection loop turns them into patterns; causes are not saved](../docs/images/memory.svg)

### The sandboxes

![The watcher makes a sandbox for each investigation and each reflection, which reach models, tools and x-ray only through an AX gateway](../docs/images/sandbox.svg)

**AX** runs the tasks, and is what our agent talks to. **Agent Substrate**, the layer below, starts, suspends and resumes the sandboxes.

Why like this: [ADR 20](../docs/adr/0020-memory-in-x-ray.md) for the memory, [ADR 11](../docs/adr/0011-lab-4-in-cluster-and-ax.md) for the sandboxes.

## Requirements

Start the [platform](../platform/README.md#start), and run `make watcher` in [agent](../agent/README.md#run). The other commands run in `agent` too, except those marked with *platform*.

| Requirement: memory | Done | Check it |
|---|---|---|
| Run x-ray on Codespaces or own infrastructure | In our cluster: [settings](../platform/xray.yaml) | http://xray.localhost/ui, sign in with *platform:* `make token` |
| Set up access in multi-tenant mode with two MCP calls | `tenant_create` and `agent_create`: [script](../platform/xray-agent.sh) | *platform:* `make xray` |
| Connect an agent with two parameters | `XRAY_MCP_URL` and `XRAY_TOKEN`: [manifest](../agent/deploy/xray/agent.yaml) | Past problems at http://triage.localhost/#issues |
| Try remember, analyze and forget | All three work | `make remember`, `make recall`, `make forget`: the chat knows your note until you delete it |
| Compare with another memory tool, if one is in use | Does not apply: the agent had no memory before | |

| Requirement: sandboxes | Done | Check it |
|---|---|---|
| Run in abox, with access to x-ray, Kubernetes and GitHub | With access to all three, but in our own cluster instead of abox | Ask the chat the question below |
| Get to know AX and AX Studio | Both are installed | *platform:* `make studio`, then http://127.0.0.1:8088 |
| Start a sample sandbox | Started, inspected, suspended and resumed | *platform:* `make sample` |
| Extra: the agent manages actors | It makes, suspends and deletes them | `make break`: a task `investigation-...` runs within seconds |
| Extra: the agent schedules tasks, such as "cluster report in 5 min" | Came with [lab 5](../lab-5/README.md) | |
| Optional: codelab on Agent Substrate | Not part of this repo | |

A question that needs all three:

> What does your memory say about the pod broken in the namespace default? Does that pod exist now? What is the latest release of the GitHub repo agent-substrate/substrate?

## How we tested

One run each in the cluster, so these are examples and not measurements:

| Test | Result |
|---|---|
| A service with a wrong image | Right cause, and the image that worked before. The model made no call to Kubernetes, as our code had already given it the facts and three earlier problems |
| A service that is not ready, before we looked up facts first | **Wrong cause** after 6 calls. To know that it happened before was not enough, so now the facts come along |
| Two broken pods at once | Two sandboxes at the same time, each ready after about a second |
| Another pod calls the MCP servers | Refused: only the agent and its sandboxes may enter their gateway |

## Common failures

| What you see | What to do |
|---|---|
| `certificate has expired` in the investigations | The Mac slept. *Platform:* `make certs` |
| 401 from x-ray | The agent has an old token. Deploy it again |
| `no admin token in the log of x-ray` | x-ray shows it only at its first start. Delete the MemoryCell of kind `x-ray-agent` with the title `admin`, restart x-ray, and run `make xray` again |
