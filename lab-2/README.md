# Lab 2: a cluster triage agent

We built our own agent instead of starting the ready one. Its code and description are in [agent](../agent/README.md).

![Lab 2 added the namespace triage, with the agent and its Kubernetes and GitHub MCP servers](../docs/images/lab-2.svg)

## Run it

1. In [platform](../platform/README.md): `make tools` and `make all`
2. In [agent](../agent/README.md#run): put your keys in `.env`, then `make deploy` and `make ui`

## Check it

Run these in `agent`:

| Requirement | Command | What you should see on the page |
|---|---|---|
| An agent that watches the cluster | `make break` | The pod `broken` appears within seconds, and its cause soon after |
| Kubernetes and GitHub MCP servers | `make substrate` | The finding for `ate-controller`, with the calls to both servers under "What the agent looked at" |
| Find the correct image version | the same | It names a [version that was released](https://github.com/agent-substrate/substrate/releases) |

`make fix` deletes both examples.

## The correct image version

Substrate's `atecontroller` runs with a version that does not exist. In our run, the agent found that `v1.0.2` was never released, and suggested `v1.0.1` or `v1.1.0` (from an earlier version of the page):

![The finding for ate-controller: version v1.0.2 was never released, use v1.0.1 or v1.1.0](../docs/images/finding.jpg)
