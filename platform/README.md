# Platform

The local Kubernetes cluster that the labs run on: three nodes, monitoring based on eBPF, a memory for the agent, sandboxes to run it in, and a demo shop. It does not contain the agent, which each lab deploys on top.

## Start it

You need a Mac with Apple Silicon, [Homebrew](https://brew.sh) and 12 GB of memory for Docker.

```bash
make tools
```

```bash
make all
```

This takes a few minutes the first time. If colima already runs with less memory, stop it first with `colima stop`. `make` lists all commands.

Every part is installed by the [Makefile](Makefile), with a fixed version, so `make down` and `make all` give the same platform again. The notes in x-ray, the AX tasks and the traces are lost with the cluster.

If the Mac slept for long, tasks in AX can fail with `certificate has expired`. This renews the certificates:

```bash
kubectl --context kind-lab -n ate-system rollout restart deployment/atenet-egress
```

| I want to | Command |
|---|---|
| See if everything runs | `make status` |
| Free memory: stop the demo shop, and start it again | `make pause`, `make resume` |
| Stop the cluster for today, and go on later | `make stop`, `make start` |
| Delete the cluster, but keep the downloaded images | `make down` |

## Web pages

These work only on the Mac that runs the cluster:

| Address | What it shows |
|---|---|
| http://grafana.localhost | Service map, requests and errors; traces under Explore → Tempo |
| http://phoenix.localhost | What the agent does: its model calls, tool calls, tokens and answers |
| http://metrics.localhost | VictoriaMetrics: try out metric queries |
| http://triage.localhost | The agent, once [lab 2](../lab-2/README.md) is deployed |
| http://xray.localhost/ui | x-ray: what the agent remembers. It asks for a token, see below |
| http://127.0.0.1:8088 | AX Studio: the sandboxes, while `make studio` runs |
| http://shop.localhost | The demo shop |
| http://shop.localhost/feature | Switches to break the shop on purpose |
| http://shop.localhost/loadgen | The shop's artificial traffic |
| http://gateway.localhost | agentgateway's admin page, read-only. It shows the gateway's whole configuration, so remove it before putting API keys there |

Tempo has no page of its own: use it through Grafana. Beyla has none either.

## What is in it

Why we chose these parts is in [ADR 13](../docs/adr/0013-platform.md), and for x-ray and AX in [ADR 20](../docs/adr/0020-memory-in-x-ray.md) and [ADR 11](../docs/adr/0011-lab-4-in-cluster-and-ax.md).

```mermaid
flowchart LR
  B([Your browser]) --> GW["agentgateway<br>*.localhost"]
  GW --> pages["Web pages of the agent, the shop,<br>Grafana, Phoenix, x-ray and others"]
  subgraph apps [What runs]
    S["Demo shop<br>about 20 services"]
    A["<b>The agent</b><br>from lab 2 or 4"]
    AX["Agent Substrate and AX<br>sandboxes"]
  end
  subgraph mon [What sees it]
    BE["Beyla<br>eBPF"]
    VM[("VictoriaMetrics<br>metrics")]
    TE[("Tempo<br>traces")]
    GR["Grafana"]
    PH["Phoenix<br>traces of the agent"]
  end
  S -.->|watched by| BE
  BE --> VM & TE
  VM & TE --> GR
  VM -->|service map| A
  TE -->|failed calls| A
  A -->|its own steps| PH
  A <-->|memory| X[("x-ray")]
  A -->|runs the reasoner in| AX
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
| [x-ray](https://github.com/triageagent-dev/x-ray) | [xray.yaml](xray.yaml), [embedder.Dockerfile](embedder.Dockerfile) | The memory of the agent, kept as Kubernetes objects |
| [Agent Substrate](https://github.com/agent-substrate/substrate) and [AX](https://github.com/google/ax) | [Makefile](Makefile), [substrate-otel.yaml](substrate-otel.yaml) | Run tasks in gVisor sandboxes that can be suspended. [Lab 4](../lab-4/README.md#3-the-reasoner-as-an-ax-task-that-sleeps) runs the reasoner of the agent there. Their metrics and traces go to VictoriaMetrics and Tempo |
| [OpenTelemetry demo](https://opentelemetry.io/docs/demo/) | [shop.yaml](shop.yaml) | A web shop of about 20 services with constant traffic, without its own monitoring |

Beyla runs privileged on every node, and nothing here but x-ray has a login. The gateway listens only on this Mac, but any pod in the cluster can use it too. Use it only for a local test cluster. Beyla looks at the namespaces `shop` and `triage`; add others under `discovery` in its file.

The metrics and traces of the shop are lost when the pod of their store is replaced. Those of the agent, in Phoenix, are on a volume and last as long as the cluster.

`make xray` creates a tenant and a token for the agent once ([xray-agent.sh](xray-agent.sh)). The token is in the Secret `agent-triage`, and that of x-ray's admin in `admin`. To sign in to x-ray, copy it without showing it:

```bash
kubectl --context kind-lab -n xray get secret agent-triage -o jsonpath='{.data.token}' | base64 -d | pbcopy
```

Downloaded images outlive the cluster. The nodes download through one cache per registry (see [registries](registries)), a container that `make up` starts outside the cluster and `make down` keeps. To free the disk space, delete the containers and volumes named `cache-*`. The container and volume `kind-registry` hold the images of the agent that lab 4 runs on AX.
