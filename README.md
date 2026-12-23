# always-on-labs

An always-on agent that watches Kubernetes clusters, decides which warnings matter, and finds the cause of the serious ones. You see the results on a web page and can ask it questions. It explains problems and suggests fixes, but never changes the cluster.

This repo is the work for the certificate labs 2, 4 and 5 of the course on always-on agents. All labs build on the same agent, written in Go.

## The labs, for review

| Lab | State | Start here |
|---|---|---|
| **Lab 2:** own agent, with Kubernetes and GitHub MCP | Done | [lab-2/README.md](lab-2/README.md) |
| **Lab on x-ray:** remote memory | Done | [lab-4/README.md, part 1](lab-4/README.md#1-the-agent-as-a-pod-with-its-memory-in-x-ray) |
| **Lab 4:** agent in the cluster, AX and sandboxes | Done; MAX partly | [lab-4/README.md, parts 2 and 3](lab-4/README.md#2-a-sample-sandbox-in-ax) |
| **Lab 5** | Open, due Dec 24, 2026 | |

### Lab 2

| Task | What we did | Where |
|---|---|---|
| Own environment and agent | A local cluster, and our own agent instead of the ready one | [platform](platform/README.md), [lab-2](lab-2/README.md) |
| Add the Kubernetes and GitHub MCP servers | Both run in the cluster, with read-only tools | [kubernetes-mcp.yaml](lab-2/deploy/kubernetes-mcp.yaml), [github-mcp.yaml](lab-2/deploy/github-mcp.yaml) |
| The igi task: find the correct image version of `atecontroller` | Solved by the agent: `v1.0.2` was never released, use `v1.0.1` or `v1.1.0` | [How to repeat it](lab-2/README.md#the-lab-task-find-the-correct-image-version) |

The answer of the agent on its web page, with the GitHub calls that led to it:

![The finding for ate-controller: version v1.0.2 was never released, use v1.0.1 or v1.1.0](docs/images/finding.jpg)

### Lab on x-ray

| Task | What we did | Where |
|---|---|---|
| Run it on own infrastructure | x-ray runs in our cluster | [platform](platform/README.md) |
| Auth for x-ray in multi-tenant mode | The two MCP calls, `tenant_create` and `agent_create` | [xray-agent.sh](platform/xray-agent.sh) |
| Connect the agent to the remote memory | The two parameters, `XRAY_MCP_URL` and `XRAY_TOKEN` | [agent-xray.yaml](lab-4/agent-xray.yaml) |
| Try to remember, analyze and forget | `make remember`, a question in the chat, `make forget` | [Steps](lab-4/README.md#remember-analyze-forget) |
| Beyond the task | The agent saves facts about each problem by itself, and starts the next investigation with them | [ADR 20](docs/adr/0020-memory-in-x-ray.md) |

### Lab 4

| Task | What we did | Where |
|---|---|---|
| Access of the agent to x-ray and the Kubernetes and GitHub MCP servers | It works from the pod and from the sandbox. We use our own cluster instead of abox | [Part 1](lab-4/README.md#1-the-agent-as-a-pod-with-its-memory-in-x-ray), [task.yaml](lab-4/task.yaml) |
| AX and AX Studio | Both installed; AX Studio opens with `make -C platform studio` | [Part 2](lab-4/README.md#2-a-sample-sandbox-in-ax) |
| A sample sandbox | Started, looked inside, suspended and resumed | [sample.yaml](lab-4/sample.yaml) |
| MAX: manage actors | Done. The reasoning part of the agent is an AX task: the agent wakes it for work, and suspends it after a minute without | [Part 3](lab-4/README.md#3-the-reasoner-as-an-ax-task-that-sleeps), [code](lab-2/internal/jobs) |
| MAX: schedule tasks, "cluster report in 5 min" | Not on request. The agent sums up the health of the cluster every 30 minutes while there are problems (`--reflection-interval`) | [ADR 6](docs/adr/0006-two-stage-model-pipeline.md#reflection-loop) |

### Questions you may have

- **Why is all code in `lab-2`?** The labs are stages of one agent, which should not exist twice. `lab-4` only has manifests and scripts ([ADR 10](docs/adr/0010-repo-layout.md)).
- **Why our own agent and cluster?** To learn how they work ([ADR 1](docs/adr/0001-build-our-own-triage-agent.md), [ADR 13](docs/adr/0013-platform.md)).
- **How do I try it?** In four steps, see [Run it](#run-it).
- **What can it not do?** See the [key limitations](lab-2/README.md#key-limitations) and the [open points](#open-points).

## How it works

```mermaid
flowchart TD
  K["Kubernetes warnings"] --> W
  M["Service map,<br>measured from real traffic"] --> W
  You([You]) <-->|web page and chat| W
  W["<b>Watcher</b>, always on<br>collects and rates warnings"]
  W <-->|how severe?| D(["Decision model<br>(system one)"])
  W -->|"serious problems, questions,<br>regular health check"| R["<b>Reasoner</b>, when needed<br>finds causes, answers, sums up"]
  R -->|"cause and fix,<br>answer, summary"| W
  W <-->|saves and reads facts| X[("Memory in x-ray,<br>from lab 4 on")]
  R -->|searches| X
  R <--> L(["Reasoning model"])
  R -->|only reads| T["Kubernetes, GitHub,<br>traces in Tempo"]
```

- The **watcher** collects the warnings, has a decision model rate them, and remembers facts about earlier problems.
- The **reasoner** uses a reasoning model to look for the cause of the serious ones, answer the chat, and regularly sum up how the clusters are doing. It is only needed now and then.
- The **decision model** is a system one model: it answers yes-or-no questions with probabilities, quickly and cheaply, and does not reason. So the expensive reasoning model only runs for what matters ([ADR 6](docs/adr/0006-two-stage-model-pipeline.md)).

Both can run in one pod, or apart: then the reasoner sleeps in a sandbox until there is work.

The start page shows what each part did:

![46 warning events became 4 problems; one needed attention, was investigated, and its cause found](docs/images/activity.jpg)

## Run it

You need a Mac with Apple Silicon, 12 GB of memory for Docker, and a Gemini API key.

1. [Start the cluster](platform/README.md#start-it)
2. [Add your keys](lab-2/README.md#run)
3. Deploy the agent: [everything in one pod](lab-4/README.md#1-the-agent-as-a-pod-with-its-memory-in-x-ray), or with [the reasoner in a sandbox](lab-4/README.md#3-the-reasoner-as-an-ax-task-that-sleeps)
4. Open http://triage.localhost and [break something](lab-4/README.md#a-real-problem)

## What is where

| Folder | What is in it | Read it to | State |
|---|---|---|---|
| [platform](platform/README.md) | The cluster and everything on it: monitoring, memory, sandboxes, demo shop | Install, break or inspect the cluster | Done |
| [lab-2](lab-2/README.md) | All code of the agent, and its manifests | Understand, configure or change the agent | Done |
| [lab-4](lab-4/README.md) | What gives the agent a memory (x-ray) and a sandbox (AX). No code | Use the memory, or run the reasoner in a sandbox | Done |
| [docs/adr](docs/adr/README.md) | Each decision, with a one-line reason and its drawbacks | Know why it is built like this | |

For a quick look inside, open these in a browser:

- [lab-2/logic.html](lab-2/logic.html): how a warning becomes a finding.
- [lab-4/memory.html](lab-4/memory.html): what the agent remembers, and how that helps.
- [lab-2/interfaces.html](lab-2/interfaces.html): which parts can be replaced, for developers.

## Open points

This is a lab, not a finished product. The points on memory and the sandbox have more detail in [lab 4](lab-4/README.md#open-points).

**To check: built, but not tested for real**

- [ ] The whole way from an empty cluster to the running page. So far only the single steps ran.
- [ ] `make -C platform stop`, then `start`.
- [ ] A spoken conversation, since the chat moved to the reasoner.
- [ ] Closing the page in the middle of an answer. The reasoner should stop; only an automated test covers it.
- [ ] Another model provider. That path only ran against a fake model.
- [ ] Several clusters at once, and a node or a disk that really fails.

**To work on**

- [ ] Lab 5: workflows with Temporal.
- [ ] Voice together with the sandbox. This waits for a release of AX with Substrate 1.1.0 ([ADR 18](docs/adr/0018-voice.md)).
- [ ] Measure whether the memory helps: the same failures with and without it, several times. We only have single examples.
- [ ] Notice services that answer with errors but cause no warning. The service map already has the numbers.
- [ ] Restart the gateway of the sandbox by itself after the Mac slept.
- [ ] Delete old images of the agent from the local registry, and old entries from x-ray.

**To think about**

- **Trust in the decision model:** what it dismisses is not saved. The reflection loop looks at it again, but a wrong "harmless" can still go unnoticed.
- **More than one investigation at a time:** our limit for model calls is reached first, so raise that before adding reasoners.
- **Who may write to the memory:** only our code does. A model could propose patterns, such as "runs out of memory every night", if code checks them.
- **Beyond the laptop:** the web pages would need a login, and logs would go to a model provider that is allowed to see them.
