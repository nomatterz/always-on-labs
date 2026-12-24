# Lab 2: the agent

We built our own agent instead of starting the ready one, to learn how each part works.

![Lab 2 added the namespace triage, with the agent and its Kubernetes and GitHub MCP servers](../docs/images/lab-2.svg)

## What we added

| What | How | What it brings |
|---|---|---|
| A watcher | It gets Warning events from Kubernetes as they happen, and never asks for them | It reacts within seconds, and costs nothing while all is well |
| A severity for each problem | A small decision model answers four yes/no questions, and rules in code decide | Only severe problems start an agent, which costs more |
| Investigations | A ReAct agent: it thinks, calls a tool, looks at the result, and decides what to do next. Its read-only tools come from three MCP servers: Kubernetes, GitHub, and Tempo for traces | A cause with evidence, and a suggested fix |
| Reflection | A second ReAct agent looks back at the whole system, not at one problem. From [lab 4](../lab-4/README.md) on, it looks after the memory | It sees what single investigations cannot: what problems have in common, what keeps coming back, and what matters most now |
| A service map | Measured from real traffic with eBPF | It knows who else is affected |

### From a warning to its cause

![Watch, decide, investigate, reflect: how a warning becomes a finding](../docs/images/pipeline.svg)

Why like this: [ADR 6](../docs/adr/0006-two-stage-model-pipeline.md). More about each step: [the agent](../agent/README.md#how-it-works).

## Requirements

Start the [platform](../platform/README.md#start) and run `make deploy` in [agent](../agent/README.md#run). These also run in `agent`; `make fix` cleans up.

| Requirement | Done | Check it |
|---|---|---|
| Set up an environment, and build an agent or start the ready one | Our own agent, on a local cluster | `make break`: the pod `broken` is on the page within seconds, and its cause soon after |
| Add the Kubernetes and GitHub MCP servers | Both run in the cluster, read-only: [Kubernetes](../agent/deploy/kubernetes-mcp.yaml), [GitHub](../agent/deploy/github-mcp.yaml) | `make substrate`: the finding lists the calls to both |
| Find the correct image version of `atecontroller` | See below | The same |

The answer of the agent for `atecontroller`:

> **Root cause:** The Deployment uses image tag v1.0.2 for container ate-controller, but version v1.0.2 was never released (latest stable release is v1.0.1, followed by v1.1.0).
>
> **Suggested fix:** Update the Deployment ate-controller image tag to v1.0.1 or v1.1.0.

## How we tested

In the cluster with a real model, mostly one run each, so these are examples and not measurements.

### How severe is it?

| What we tried | What happened | What we did |
|---|---|---|
| Ask the decision model one broad question: "does it need attention?" | 7 of 12 cases with known answers were right | Four narrow questions instead: 12 of 12 on a similar set |
| Ask it whether a service is critical, for 8 services | It was at least 84% sure for the essential ones, and at most 69% for the others | It counts only from 75% on |
| Break the payment service of the shop | The problem was "high", and dropped a little later, as the measured failures lag by a minute or two | A critical problem stays critical until it is over |
| Also show it the patterns of past problems | Its other answers changed: one pod went from 88% to 17% "broken" | Only the investigation gets the patterns |

### What is the cause?

| What we tried | What happened | What we did |
|---|---|---|
| The task of the lab: a version of `atecontroller` that does not exist | The right cause. In a later run, the finding was empty: GitHub had returned 356 KB, about 105,000 tokens | The agent gets the start of a large result and searches the rest. The next call went from 116,000 to 18,000 tokens ([ADR 19](../docs/adr/0019-large-tool-results.md)) |
| A wrong image for the checkout service | The right cause after 18 seconds | |
| A failing Job | The right cause after 3 calls | |
| Repair a service | The problem stayed open: Kubernetes warns when something breaks, but does not say when it works again | The agent looks up open problems once a minute, and closes them |
| Take down a service while the model is overloaded and its quota runs out | No cause was found | The agent keeps its own limits for each model, and tries again later ([ADR 17](../docs/adr/0017-model-limits.md)) |

### Who depends on whom?

| What we tried | What happened | What we did |
|---|---|---|
| Measure the service map of the demo shop | 34 of 35 documented connections, and no wrong one | |
| Services that were connected before the measuring started | Their calls were missing | Restarting the services fixed it |

### Automated

`make test` in `agent` needs no cluster and costs nothing: it uses fake models. Each test checks one behavior, such as:

- The model cannot lower the severity that a fixed rule sets.
- 40 copies of a pod with the same problem are investigated once.
- A pod that was deleted is not investigated.
- If GitHub does not answer, the investigation goes on without it.

### Not tested

A failing node or disk, several clusters at once, and our own limit per day.
