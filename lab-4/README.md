# Lab 4: the agent with a memory, and in sandboxes

Two labs in one: the memory with x-ray, and lab 4 with AX. It is the same [agent](../agent/README.md) as in [lab 2](../lab-2/README.md).

![Lab 4 added the namespaces xray, ax-system, ate-system and ate-workers](../docs/images/lab-4.svg)

Start the [platform](../platform/README.md) with `make all`, and put your keys in `agent/.env`. All commands below run in `agent`, except those marked with *platform*.

## The memory

![Facts and the service map are saved in x-ray and given to later investigations; the reflection loop turns them into patterns; causes are not saved](../docs/images/memory.svg)

Open [memory.html](../agent/memory.html) in a browser for the details.

| Requirement | Command | What you should see |
|---|---|---|
| x-ray on own infrastructure, with access in multi-tenant mode | *platform:* `make xray`, part of `make all` | A tenant and a token for the agent, made with the MCP calls in [xray-agent.sh](../platform/xray-agent.sh) |
| Connect the agent with two parameters | `make memory` | Past issues at http://triage.localhost/#issues. The parameters are in [deploy/xray](../agent/deploy/xray/agent.yaml) |
| Remember, analyze, forget | `make remember`, `make recall`, `make forget` | The chat knows your note until you delete it |

To check that the agent reaches x-ray, Kubernetes and GitHub, ask the chat one question that needs all three:

> What does your memory say about the pod broken in the namespace default? Does that pod exist now? What is the latest release of the GitHub repo agent-substrate/substrate?

## The sandboxes

![The watcher makes a sandbox for each investigation and each reflection, which reach models, tools and x-ray only through an AX gateway](../docs/images/sandbox.svg)

**AX** runs the tasks, and is what our agent talks to. **Agent Substrate** is the layer below, which starts, suspends and resumes the sandboxes.

| Requirement | Command | What you should see |
|---|---|---|
| A sample sandbox | *platform:* `make sample` | The kernel of gVisor instead of that of the node, and a file from the sandbox |
| AX Studio | *platform:* `make studio` | All tasks at http://127.0.0.1:8088 |
| The agent manages actors | `make watcher`, then `make break` | A new task `investigation-...` runs within seconds, and is suspended when it has the cause. With a second broken pod, there are two at the same time |

`make full` runs everything in one pod instead, without sandboxes.

[ADR 11](../docs/adr/0011-lab-4-in-cluster-and-ax.md) says why only the reasoner is in a sandbox.

## Common failures

| What you see | What to do |
|---|---|
| `certificate has expired` in the investigations | The Mac slept. *Platform:* `make certs` |
| 401 from x-ray | The agent has an old token. `make memory` copies the current one |
| `no admin token in the log of x-ray` | x-ray shows it only at its first start. Delete the MemoryCell of kind `x-ray-agent` with the title `admin`, restart x-ray, and run `make xray` again |
