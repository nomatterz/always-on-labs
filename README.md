# always-on-labs

An always-on agent that watches Kubernetes clusters, decides which warnings matter, and finds the cause of the serious ones. You see the results on a web page and can ask it questions. It explains problems and suggests fixes, but never changes the cluster.

This repo is the work for the labs of the course on always-on agents. All of them build on the same agent, written in Go.

## The labs, for review

Each row is a requirement from the lab texts, with its number there.

| Task | Requirement | What we did | Where to find it |
|---|---|---|---|
| **Lab 2** | | | [lab-2](lab-2/README.md) |
| 1 | Set up an environment, and build an agent or start the ready one | Our own agent in Go, on a local cluster | [Agent](lab-2/README.md), [cluster](platform/README.md) |
| 2 | Add the Kubernetes and GitHub MCP servers | Both run in the cluster, with read-only tools | [kubernetes-mcp.yaml](lab-2/deploy/kubernetes-mcp.yaml), [github-mcp.yaml](lab-2/deploy/github-mcp.yaml) |
| 2 | The igi task: find the correct image version of Substrate's `atecontroller` | The agent found it: `v1.0.2` was never released, use `v1.0.1` or `v1.1.0` | [Screenshot](#the-answer-to-the-igi-task), [how to repeat it](lab-2/README.md#the-lab-task-find-the-correct-image-version) |
| **Memory with x-ray,** the lab before lab 4 | | | [lab-4, part 1](lab-4/README.md#1-the-agent-as-a-pod-with-its-memory-in-x-ray) |
| 1 | Run it on Codespaces or own infrastructure | x-ray runs in our cluster | [xray.yaml](platform/xray.yaml) |
| 2 | Auth for x-ray in multi-tenant mode, with two MCP calls | `tenant_create` and `agent_create` | [xray-agent.sh](platform/xray-agent.sh) |
| 3 | Connect an agent to the remote memory, with two parameters | `XRAY_MCP_URL` and `XRAY_TOKEN` | [agent-xray.yaml](lab-4/agent-xray.yaml) |
| 4 | Try to remember, analyze and forget | All three. The agent also saves facts about each problem by itself, and uses them in the next investigation | [Steps](lab-4/README.md#remember-analyze-forget), [code](lab-2/internal/memory) |
| 5 | Compare with another memory tool, if one is in use | Does not apply: the agent had no memory before | |
| **Lab 4** | | | [lab-4](lab-4/README.md) |
| 1 | Run in abox, and fix the agent's access to x-ray and the Kubernetes and GitHub MCP servers | The agent uses all three, from its pod and from a sandbox. We use our own cluster instead of abox | [Try it](lab-4/README.md#remember-analyze-forget), [rules of the sandbox](lab-4/task.yaml) |
| 2 | Get to know AX and AX Studio | Both installed and used | [Part 2](lab-4/README.md#2-a-sample-sandbox-in-ax) |
| 3 | Start a sample sandbox, and see what AX can do | Started, looked inside, suspended and resumed | [Part 2](lab-4/README.md#2-a-sample-sandbox-in-ax), [sample.yaml](lab-4/sample.yaml) |
| MAX | The agent manages actors | Its reasoning part is two AX tasks: one investigates, one organizes the memory. It wakes each for work and suspends it after a minute without | [Part 3](lab-4/README.md#3-the-reasoner-as-ax-tasks-that-sleep), [code](lab-2/internal/jobs) |
| MAX | The agent schedules tasks: "cluster report in 5 min" | So far, a health summary every 30 minutes, or every 3 hours with the stronger model, while there are problems, but no report on request | [ADR 6](docs/adr/0006-two-stage-model-pipeline.md#reflection-loop) |
| Optional | Codelab on Agent Substrate | Not part of this repo | |

### The answer to the igi task

The agent's web page, with the GitHub calls that led to the answer:

![The finding for ate-controller: version v1.0.2 was never released, use v1.0.1 or v1.1.0](docs/images/finding.jpg)

### Questions you may have

- **Why is all code in `lab-2`?** The labs are stages of one agent, which should not exist twice. `lab-4` only has manifests and scripts ([ADR 10](docs/adr/0010-repo-layout.md)).
- **Why our own agent and cluster?** To learn how they work ([ADR 1](docs/adr/0001-build-our-own-triage-agent.md), [ADR 13](docs/adr/0013-platform.md)).
- **How do I try it?** In four steps, see [Run it](#run-it).
- **What can it not do?** See the [key limitations](lab-2/README.md#key-limitations) and the [open points](#open-points).

## How it works

![The watcher collects and rates warnings; the reasoner finds causes and patterns, and answers questions, with x-ray as memory and read-only tools](docs/images/overview.svg)

- The **watcher** collects the warnings, has a decision model rate them, and remembers facts about earlier problems.
- The **reasoner** uses a reasoning model to look for the cause of the serious ones and to answer the chat. In its **reflection loop** it regularly reviews what happened, finds patterns, and decides what the memory keeps. It is only needed now and then.
- The **decision model** is a system one model: it answers yes-or-no questions with probabilities, quickly and cheaply, and does not reason. So the expensive reasoning model only runs for what matters ([ADR 6](docs/adr/0006-two-stage-model-pipeline.md)).

Both can run in one pod, or apart: then the reasoner sleeps in two sandboxes until there is work, one for investigations and the chat, one for the reflection loop.

The start page shows what each part did:

![46 warning events became 4 problems; one needed attention, was investigated, and its cause found](docs/images/activity.jpg)

## Run it

You need a Mac with Apple Silicon, 12 GB of memory for Docker, and a Gemini API key.

1. [Start the cluster](platform/README.md#start-it)
2. [Add your keys](lab-2/README.md#run)
3. Deploy the agent: [everything in one pod](lab-4/README.md#1-the-agent-as-a-pod-with-its-memory-in-x-ray), or with [the reasoner in a sandbox](lab-4/README.md#3-the-reasoner-as-ax-tasks-that-sleep)
4. Open http://triage.localhost and [break something](lab-4/README.md#a-real-problem)

## What is where

| Folder | What is in it | Read it to |
|---|---|---|
| [platform](platform/README.md) | The cluster and everything on it: monitoring, memory, sandboxes, demo shop | Install, break or inspect the cluster |
| [lab-2](lab-2/README.md) | All code of the agent, and its manifests | Understand, configure or change the agent |
| [lab-4](lab-4/README.md) | What gives the agent a memory (x-ray) and a sandbox (AX). No code | Use the memory, or run the reasoner in a sandbox |
| [docs/adr](docs/adr/README.md) | Each decision, with a one-line reason and its drawbacks | Know why it is built like this |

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
- [ ] Delete old images of the agent from the local registry, which stay forever.

**To think about**

- **Trust in the decision model:** what it dismisses is not saved. The reflection loop looks at it again, but a wrong "harmless" can still go unnoticed.
- **More than one investigation at a time:** our limit for model calls is reached first, so raise that before adding reasoners.
- **How good the patterns are:** code checks which issues a pattern is based on, but not its wording. A stronger model for the reflection loop should help.
- **Beyond the laptop:** the web pages would need a login, and logs would go to a model provider that is allowed to see them.
