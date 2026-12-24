# always-on-labs

An always-on agent in Go that watches Kubernetes clusters, picks out the problems that matter, and finds their cause. For each severe problem it starts a sub-agent in a sandbox. It only reads, and never changes the cluster.

![Warnings go to a pod that is always on and decides how severe they are. For a severe problem, it makes a sandbox in which a ReAct agent looks for the cause. x-ray is the memory, and Temporal keeps each finished step](docs/images/overview.svg)

## The labs

All labs build on this one agent. Each page says what we added, what it brings, and how we tested it.

| Lab | What we added |
|---|---|
| [Lab 2](lab-2/README.md) | The agent itself, with MCP servers for Kubernetes, GitHub and traces |
| [Lab 4](lab-4/README.md) | A memory in x-ray, and a sandbox in AX for each sub-agent |
| [Lab 5](lab-5/README.md) | Workflows in Temporal: work goes on after a restart, and can be scheduled |

## Run it

On a Mac with Apple Silicon, with your keys in [`agent/.env`](agent/README.md#run):

```bash
make -C platform tools all
```

```bash
make -C agent watcher TEMPORAL=1
```

Then open http://triage.localhost.

## Read more

| | |
|---|---|
| [Open items](OPEN_ITEMS.md) | **What we are not sure about, and would like to discuss** |
| [Decisions](docs/adr/README.md) | Why it is built like this, and [how it compares with the mentor's agent](docs/adr/0001-build-our-own-triage-agent.md#compared-with-the-mentors-agent) |
| [The agent](agent/README.md) | How it works, its code and settings |
| [The platform](platform/README.md) | The local cluster and all web pages |
