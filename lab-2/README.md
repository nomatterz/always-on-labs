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

How these work together: [the agent](../agent/README.md#how-it-works). Why: [ADR 6](../docs/adr/0006-two-stage-model-pipeline.md).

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

- **Automated:** `make test` in `agent`, with fake models, so it costs nothing.
- **In the cluster:** wrong images, a container without enough memory, a failing readiness probe and a failing Job, in our own pods and in a demo shop of about 20 services.
- **The four questions:** on 12 cases with known answers, they got 12 right. One broad question, "does it need attention?", got 7 of 12 on a similar set.
