# Platform

![The kind cluster with its namespaces: triage, xray, monitoring, shop, ax-system, ate-system, ate-workers, temporal and agentgateway-system](../docs/images/platform.svg)

Everything around the [agent](../agent/README.md), which is deployed on top. [ADR 13](../docs/adr/0013-platform.md) says why we chose these parts.

## Start

You need a Mac with Apple Silicon, [Homebrew](https://brew.sh) and 12 GB of memory for Docker.

1. `make tools`
2. `make all`, a few minutes the first time

`make` lists all other commands, such as to pause, stop or delete the cluster.

## Web pages

| Address | What it shows |
|---|---|
| http://triage.localhost | The agent |
| http://phoenix.localhost | What the agent did: its model calls, tool calls and tokens |
| http://xray.localhost/ui | What the agent remembers. `make token` copies the token to sign in |
| http://temporal.localhost | The workflows of the agent, step by step |
| http://127.0.0.1:8088 | The sandboxes, while `make studio` runs |
| http://grafana.localhost | Service map, requests, errors and traces of the shop |
| http://metrics.localhost | Metric queries |
| http://shop.localhost | The demo shop. Break it at `/feature`, see its traffic at `/loadgen` |
| http://gateway.localhost | The gateway that serves these pages |

## Gateways

![The agent and its sandboxes reach everything through the gateway agents, and nobody else may enter it](../docs/images/gateways.svg)

[agents-gateway.yaml](agents-gateway.yaml) has all routes. `kubectl -n agentgateway-system logs deploy/agents` shows each call.

## Good to know

- **Only for a local test cluster:** only x-ray has a login, and Beyla runs privileged on every node.
- `make down` deletes the cluster with the memory, the tasks, the workflows and the traces. The downloaded images stay, in the containers and volumes named `cache-*`.
- If the Mac slept and tasks fail with `certificate has expired`, run `make certs`.
