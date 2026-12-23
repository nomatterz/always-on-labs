# always-on-labs

Will complete the labs by Dec 24, 2026

An always-on agent in Go that watches Kubernetes clusters, decides which warnings matter, and finds the cause of the serious ones. It explains problems and never changes the cluster.

| Folder | What it is | State |
|---|---|---|
| [lab-2](lab-2/README.md) | The agent: what it does, how it works, its limitations, and how to run it | Done |
| [lab-4](lab-4/README.md) | The same agent with x-ray as its memory, and split: the watcher is a pod, the reasoner sleeps on AX until needed | In progress |
| lab-5 | Optional Temporal workflows | Planned |
| [platform](platform/README.md) | The local cluster that all labs run on, with monitoring and a demo shop | Done |
| [docs/adr](docs/adr/README.md) | The decisions and the reasons for them | |

## Architecture decisions

The [ADRs](docs/adr/README.md) cover all three certificate labs (2, 4 and 5) together, not one set per lab, because the labs are connected: they are stages of the same agent.

- **Lab 2** builds the agent.
- **Lab 4** gives the same agent a memory, and moves its investigations into a sandbox on AX.
- **Lab 5** adds optional Temporal workflows to it.

A decision made in lab 2 therefore has to hold in labs 4 and 5. The ADR index shows which labs each decision applies to.
