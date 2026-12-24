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

![The watcher makes a new sandbox for each agent. All calls of the agents, to the model, the tools and x-ray, have to pass the AX gateway](../docs/images/sandbox.svg)

The agents do the work: they think with the model, call the tools and search the memory. **The AX gateway is only the door** of the sandbox. Every call has to pass it. It lets through what is on the list for this kind of agent, and adds the real keys, which the agent never sees. The chat is an agent of the same kind as the investigator, but keeps one sandbox, which sleeps between questions.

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

In the cluster with a real model, mostly one run each, so these are examples and not measurements.

### How does Agent Substrate behave?

| What we tried | What happened | What we did |
|---|---|---|
| A sample sandbox: write a file, suspend, resume | It has a kernel of its own (gVisor). The first start took 13 seconds, a resume about 1, and the file was still there | |
| The whole agent in a sandbox | It worked, but had no point: a watcher that sleeps misses events, and one that never sleeps gains nothing | Only the ReAct agents are in sandboxes |
| Two sandboxes that sleep and wake again for each job | They woke in 1 to 3 seconds. One that is suspended in the middle of a job would finish it when it wakes, even if nobody needs it any more | First, we let it ask whether its job is still wanted. Later, we changed to a new sandbox for each job |
| A new sandbox for each job, two at the same time | Each was ready after about a second. One worker pod takes several sandboxes | This is what we use now |
| Kill the agent in the middle of an investigation | The old sandbox was suspended. A new one finished the work, with the steps kept by [Temporal](../lab-5/README.md) | |
| Calls out of the sandbox | The gateway adds the keys to HTTP requests, and lets gRPC to Temporal through. It refuses a WebSocket that needs a key, so there is no voice in a sandbox | Voice only works in one pod, until AX has a newer Substrate ([ADR 18](../docs/adr/0018-voice.md)) |
| Let the Mac sleep | The certificate of the gateway expired, and the agents could not reach anything | `make certs`, see [below](#common-failures) |

Where we think a sandbox is worth it, and where not: [open items](../OPEN_ITEMS.md#4-where-do-we-need-agent-substrate).

### Does the memory help?

| What we tried | What happened | What we did |
|---|---|---|
| A service that is not ready. The agent only knew that it had happened before | **The wrong cause** after 6 calls | Our code now looks up the facts first, and gives them to the agent |
| A service with a wrong image, with these facts and three earlier problems | The right cause, and the image that worked before, without a call to Kubernetes | |
| Reflection with a light model, and with a stronger one | The light one wrote "fails repeatedly". The stronger one saw that three services failed right after a wrong image | We use the light one, as it has 500 free calls a day instead of 20. Still [open](../OPEN_ITEMS.md#3-what-should-the-memory-keep) |

### Who can reach what?

| What we tried | What happened | What we did |
|---|---|---|
| Another pod calls the MCP servers | Refused | Only the agent and its sandboxes may enter their gateway |

### Automated

`make test` in `agent`, with fake sandboxes and a fake memory. Each test checks one behavior, such as:

- Each investigation gets a sandbox of its own, and several run at the same time.
- Sandboxes from before a restart are put to sleep, and only the newest 10 are kept.
- The conclusion of a model is never saved.
- Facts younger than 12 hours cannot be dropped, whatever the model wants.

### Not tested

More sandboxes than fit on the workers, and a memory with thousands of problems.

## Common failures

| What you see | What to do |
|---|---|
| `certificate has expired` in the investigations | The Mac slept. *Platform:* `make certs` |
| 401 from x-ray | The agent has an old token. Deploy it again |
| `no admin token in the log of x-ray` | x-ray shows it only at its first start. Delete the MemoryCell of kind `x-ray-agent` with the title `admin`, restart x-ray, and run `make xray` again |
