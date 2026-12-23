# always-on-labs

An always-on agent that watches Kubernetes clusters, decides which warnings matter, and finds the cause of the serious ones. You see the results on a web page and can ask it questions. It explains problems and suggests fixes, but never changes the cluster.

This repo has the agent, a local cluster to run it on, and a demo shop to break. It is the work for labs 2, 4 and 5 of a course on always-on agents. Will complete the labs by Dec 24, 2026.

## How it works

```mermaid
flowchart TD
  K["Kubernetes warnings"] --> W
  M["Service map,<br>measured from real traffic"] --> W
  You([You]) <-->|web page and chat| W
  W["<b>Watcher</b>, always on<br>collects and rates warnings"]
  W <-->|how severe?| D(["Small model"])
  W -->|"serious problems, questions,<br>regular health check"| R["<b>Reasoner</b>, when needed<br>finds causes, answers, sums up"]
  R -->|"cause and fix,<br>answer, summary"| W
  W <-->|saves and reads facts| X[("Memory in x-ray,<br>from lab 4 on")]
  R -->|searches| X
  R <--> L(["Large model"])
  R -->|only reads| T["Kubernetes, GitHub,<br>traces in Tempo"]
```

- The **watcher** collects the warnings, has a small, cheap model rate them, and remembers facts about earlier problems.
- The **reasoner** looks for the cause of the serious ones, answers the chat, and regularly sums up how the clusters are doing. It is only needed now and then.

Both can run in one pod, or apart: then the reasoner sleeps in a sandbox until there is work.

## Start it

You need a Mac with Apple Silicon, [Homebrew](https://brew.sh), 12 GB of memory for Docker, and a [Gemini API key](https://aistudio.google.com/apikey). Run all commands in this folder.

**1. Create the cluster,** with monitoring, sandboxes and the demo shop. The first time takes a few minutes.

```bash
make -C platform tools
```

```bash
make -C platform all
```

**2. Add your keys** to a new file `lab-2/.env`, which Git ignores. The GitHub token is optional; [lab 2](lab-2/README.md#run) says how to create one.

```
GEMINI_API_KEY=...
GITHUB_TOKEN=...
```

**3. Deploy the agent.** Choose one; you can switch at any time.

| Command | What you get |
|---|---|
| `make -C lab-4 deploy` | Everything in one pod, also voice |
| `make -C lab-4 watcher` | The watcher as a pod, and the reasoner in a sandbox that sleeps. No voice |

To go back from the second to the first, use `make -C lab-4 full`.

**4. Open the page:** http://triage.localhost

## Try it

Give a service of the shop an image that does not exist:

```bash
kubectl --context kind-lab -n shop set image deployment/checkout checkout=ghcr.io/open-telemetry/demo:9.9.9-checkout
```

Within a minute or so, the page shows the problem, its cause and the right image. Ask about it in the [chat](http://triage.localhost/#chat), then undo it:

```bash
kubectl --context kind-lab -n shop rollout undo deployment/checkout
```

## Everyday commands

| I want to | Command |
|---|---|
| See if everything runs | `make -C platform status` |
| Read the logs of the agent | `make -C lab-2 logs` |
| Deploy a change of the code or of `.env` | the command of step 3 again |
| Run the tests | `make -C lab-2 test` |
| Free memory for a while | `make -C platform pause`, then `resume` |
| Stop for today, and go on later | `make -C platform stop`, then `start` |
| Delete the cluster, but keep the downloaded images | `make -C platform down` |

`make -C platform`, `make -C lab-2` and `make -C lab-4` list all commands.

| Page | What it shows |
|---|---|
| http://triage.localhost | The agent: problems, causes, service map and chat |
| http://phoenix.localhost | What the agent did: each prompt, tool call and token |
| http://grafana.localhost | Requests and errors of the shop |
| http://xray.localhost/ui | What the agent remembers |
| http://shop.localhost | The demo shop |

The [platform](platform/README.md#web-pages) has a few more. All of them work only on this Mac.

**If something fails:** see the common failures of [lab 4](lab-4/README.md#common-failures). If the Mac slept for long, the sandbox often needs [this command](platform/README.md#start-it).

## What is where

| Folder | What is in it | Read it to | State |
|---|---|---|---|
| [platform](platform/README.md) | The cluster and everything on it: monitoring, memory, sandboxes, demo shop | Install, break or inspect the cluster | Done |
| [lab-2](lab-2/README.md) | All code of the agent, and its manifests | Understand, configure or change the agent | Done |
| [lab-4](lab-4/README.md) | What gives the agent a memory (x-ray) and a sandbox (AX). No code | Use the memory, or run the reasoner in a sandbox | Done |
| lab-5 | Optional workflows with Temporal | | Planned |
| [docs/adr](docs/adr/README.md) | Each decision, with a one-line reason and its drawbacks | Know why it is built like this | |

All code is in `lab-2`, because the labs are stages of the same agent, which should not exist twice ([ADR 10](docs/adr/0010-repo-layout.md)). For the same reason, the decisions cover all labs together.

For a quick look inside, open these in a browser:

- [lab-2/logic.html](lab-2/logic.html): how a warning becomes a finding.
- [lab-4/memory.html](lab-4/memory.html): what the agent remembers, and how that helps.
- [lab-2/interfaces.html](lab-2/interfaces.html): which parts can be replaced, for developers.

## Good to know

- What the agent reads, including pod logs, goes to the model provider.
- The web pages have no login, except x-ray. Use this only as a local test cluster.
- The agent keeps to its own [limits for model calls](docs/adr/0017-model-limits.md), so that a free Gemini key is enough to try it.
- It only notices problems that cause a Kubernetes warning. [More limitations](lab-2/README.md#key-limitations)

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

- **Trust in the small model:** what it dismisses is not saved. The reflection loop looks at it again, but a wrong "harmless" can still go unnoticed.
- **More than one investigation at a time:** our limit for model calls is reached first, so raise that before adding reasoners.
- **Who may write to the memory:** only our code does. A model could propose patterns, such as "runs out of memory every night", if code checks them.
- **Beyond the laptop:** the web pages would need a login, and logs would go to a model provider that is allowed to see them.
