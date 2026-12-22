# Platform

The local Kubernetes cluster that the labs run on: three nodes, monitoring based on eBPF, and a demo shop. It does not contain the agent, which each lab deploys on top.

## Start it

You need a Mac with Apple Silicon, [Homebrew](https://brew.sh) and 12 GB of memory for Docker.

```bash
make tools
```

```bash
make all
```

This takes a few minutes the first time. If colima already runs with less memory, stop it first with `colima stop`. `make` lists all commands.

## Web pages

These work only on the Mac that runs the cluster:

| Address | What it shows |
|---|---|
| http://grafana.localhost | Service map, requests and errors; traces under Explore → Tempo |
| http://phoenix.localhost | What the agent does: its model calls, tool calls, tokens and answers |
| http://metrics.localhost | VictoriaMetrics: try out metric queries |
| http://triage.localhost | The agent, once [lab 2](../lab-2/README.md) is deployed |
| http://shop.localhost | The demo shop |
| http://shop.localhost/feature | Switches to break the shop on purpose |
| http://shop.localhost/loadgen | The shop's artificial traffic |
| http://gateway.localhost | agentgateway's admin page, read-only. It shows the gateway's whole configuration, so remove it before putting API keys there |

Tempo has no page of its own: use it through Grafana. Beyla has none either.

## What is in it

```text
shop <── seen by ── Beyla ── metrics ──> VictoriaMetrics ──┬──> Grafana
                          └─ traces ───> Tempo ────────────┴──> the agent ── traces ──> Phoenix
```

| Part | File | Purpose |
|---|---|---|
| Cluster | [kind.yaml](kind.yaml) | One control plane and two workers, so that a node can fail |
| [agentgateway](https://agentgateway.dev) | [gateway.yaml](gateway.yaml) | Serves the web pages at `http://<name>.localhost` |
| [metrics-server](https://github.com/kubernetes-sigs/metrics-server) | [Makefile](Makefile) | CPU and memory in use now, for `kubectl top` and tools like k9s. It keeps no history |
| [Beyla](https://grafana.com/docs/beyla/latest/) | [monitoring/beyla.yaml](monitoring/beyla.yaml) | Sees with eBPF who calls whom, without changing the applications |
| [VictoriaMetrics](https://docs.victoriametrics.com/) | [monitoring/victoriametrics.yaml](monitoring/victoriametrics.yaml) | Stores the metrics for 2 days |
| [Tempo](https://grafana.com/docs/tempo/latest/) | [monitoring/tempo.yaml](monitoring/tempo.yaml) | Stores the traces; has an MCP server at `/api/mcp` |
| [Phoenix](https://arize.com/docs/phoenix) | [monitoring/phoenix.yaml](monitoring/phoenix.yaml) | Shows the traces of the agent itself, kept for 14 days |
| Grafana | [monitoring/grafana.yaml](monitoring/grafana.yaml) | Service map, requests and errors |
| [OpenTelemetry demo](https://opentelemetry.io/docs/demo/) | [shop.yaml](shop.yaml) | A web shop of about 20 services with constant traffic, without its own monitoring |

Beyla runs privileged on every node, and nothing here has a login. The gateway listens only on this Mac, but any pod in the cluster can use it too. Use it only for a local test cluster. Beyla looks at the namespaces `shop` and `triage`; add others under `discovery` in its file.

The metrics and traces of the shop are lost when the pod of their store is replaced. Those of the agent, in Phoenix, are on a volume and last as long as the cluster.

Downloaded images outlive the cluster. The nodes download through one cache per registry (see [registries](registries)), a container that `make up` starts outside the cluster and `make down` keeps. To free the disk space, delete the containers and volumes named `cache-*`.
