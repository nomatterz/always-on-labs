# Lab 2: cluster triage agent

An always-on agent that watches Kubernetes clusters, picks out the warnings that matter, and finds their cause. It only reads: it explains a problem and suggests a fix, but never changes anything.

## How it works

![Watch, decide, investigate, reflect: how a warning becomes a finding](../docs/images/pipeline.svg)

1. **Watch.** It receives the Warning events of the clusters and keeps one record per resource ([ADR 2](../docs/adr/0002-event-trigger.md)).
2. **Decide.** A decision model and fixed rules set the severity. It is a system one model: made for quick, cheap decisions, not for reasoning. They also look at which services depend on the broken one ([ADR 6](../docs/adr/0006-two-stage-model-pipeline.md), [ADR 14](../docs/adr/0014-service-map.md)).
3. **Investigate.** For high severity, a reasoning model looks for the cause at once, and for the others when you click "Investigate", with read-only Kubernetes, GitHub and Tempo tools ([ADR 8](../docs/adr/0008-read-only-mcp-tools.md), [ADR 15](../docs/adr/0015-traces-for-investigations.md)).
4. **Reflect.** From time to time the reasoning model reviews all past and open issues together. It finds patterns, and says what matters most now.

Here all of this runs in one pod. [Lab 4](../lab-4/README.md#3-the-reasoner-as-ax-tasks-that-sleep) adds a memory, and can move steps 3 and 4 and the chat into a sandbox that sleeps until there is work.

Open [logic.html](logic.html) in a browser for the full flow, and [interfaces.html](interfaces.html) for the parts that can be replaced.

## What it can do

- Show on a [web page](../docs/adr/0009-embedded-web-ui.md) what is broken, why, and whether things get better or worse.
- Draw a live map of which service calls which.
- Answer questions in a chat or [by voice](../docs/adr/0018-voice.md).
- Answer other agents, as an [MCP server](../docs/adr/0008-read-only-mcp-tools.md).
- Watch [several clusters](../docs/adr/0003-multi-cluster.md) and use [other model providers](../docs/adr/0007-provider-agnostic-models.md).
- Stay within [limits for model use](../docs/adr/0017-model-limits.md), and record [every step it takes](../docs/adr/0016-traces-of-the-agent.md).

## Key limitations

| Limitation | Why |
|---|---|
| It only notices problems that cause a Warning event | [ADR 2](../docs/adr/0002-event-trigger.md) |
| A restart loses its findings; with [x-ray](../lab-4/README.md) it still knows and shows earlier problems | [ADR 20](../docs/adr/0020-memory-in-x-ray.md) |
| "Resolved" means that Kubernetes says the resource is healthy again or gone. If it does not say, the issue only "went quiet" after 15 minutes without warnings, which does not prove a fix | [ADR 2](../docs/adr/0002-event-trigger.md) |
| Problems of medium severity can wait 30 minutes or longer | [ADR 6](../docs/adr/0006-two-stage-model-pipeline.md) |
| It recommends fixes but cannot apply them | [ADR 8](../docs/adr/0008-read-only-mcp-tools.md) |
| What it reads, including pod logs, goes to the model provider | [ADR 8](../docs/adr/0008-read-only-mcp-tools.md) |
| The web page has no login, so it is only for a local test cluster | [ADR 9](../docs/adr/0009-embedded-web-ui.md) |
| The map only shows connections used in the last 24 hours | [ADR 14](../docs/adr/0014-service-map.md) |
| Voice works only with Gemini, and only while everything runs in one pod | [ADR 18](../docs/adr/0018-voice.md) |

## Run

Start the [platform](../platform/README.md) first. The agent only needs its cluster and gateway (`make up gateway` there), not the monitoring or the shop. The commands below run in `lab-2`; `make` lists them all. To change or test the code, also install Go with `brew install go`.

Put your key in `lab-2/.env`, which Git ignores:

```
GEMINI_API_KEY=...
GITHUB_TOKEN=...
```

For `GITHUB_TOKEN`, create a [fine-grained token](https://github.com/settings/personal-access-tokens/new) with access to "Public repositories (read-only)", no other permissions and a short expiry. Without it the agent works, but has no GitHub tools.

```bash
make deploy
```

This builds the agent and deploys three things to the test cluster:

- [deploy/agent.yaml](deploy/agent.yaml): the agent. Its account can only read, except Secrets, which it cannot see. It gets everything in `.env` through a Kubernetes Secret.
- [deploy/kubernetes-mcp.yaml](deploy/kubernetes-mcp.yaml): the Kubernetes MCP server, which gives the reasoning model its read-only tools. It cannot read Secrets.
- [deploy/github-mcp.yaml](deploy/github-mcp.yaml): the GitHub MCP server, with read-only tools for releases, tags and files. It holds no token: the agent sends its own with each request.

Run `make deploy` again after changing the code or `.env`. Then open the web page, at http://triage.localhost:

```bash
make ui
```

The chat at http://triage.localhost/#chat answers questions about the whole cluster, such as "what is broken right now?" or "what depends on payment?". The button "Ask about this" on an issue opens it with that issue. "Talk" starts a spoken conversation in the same chat, with the live model of `VOICE_MODEL`, which answers from what the agent already knows. Only questions that take more, such as what is in a pod's log, go to the slower chat model. A conversation ends after `VOICE_MAX_DURATION` (10 minutes). The microphone needs Chrome or another browser that trusts `.localhost`.

Investigations and the chat can also count failed requests in the traces of the [platform](../platform/README.md), with the MCP server of Tempo (`--tempo-mcp-url`).

To see what the agent itself does, with every prompt, tool call and token count, open http://phoenix.localhost and choose the project `triage-agent`.

The **map** draws each service as a dot, with arrows to what it calls. Services that belong together are close together, and failing connections and open issues stand out. Click a dot to see its callers, what it calls, call rates and issues.

The page has three panes for warnings. **Activity** shows what the agent did in the last hour, with a row for each component: how many warning events the watcher caught and how many problems they are about, what the decision model said, how the investigations ended, and when the reflection loop ran. Select a part, such as "no cause found", to list those problems with the reason. All copies of the same pod count as one problem, also those that were replaced since. **Events** lists the last 500 warning events as they came in, with what the agent did about each. **Issues** shows whether the clusters are getting better or worse: what is open now, what is new, what is resolved or went quiet, and a chart of open issues over the same hour. Once a minute, the agent asks Kubernetes about the resources of these issues. An issue is **resolved** once its resource is gone, or healthy and without warnings for 2 minutes. It stays open while the resource says that it is broken. For a resource that does not report its health, the issue goes quiet about 15 minutes after the last warning, because ongoing problems repeat theirs about every 5 minutes. A new warning opens it again.

Problems of **high severity are investigated at once**: ongoing ones of a node, in a critical namespace (`--critical-namespaces`), of at least 5 pods in one namespace (`--blast-radius`), or those that the decision model expects to affect users or other services, for which it gets the place of the service on the service map. The questions and rules are in [internal/decision](internal/decision). For everything else **you decide**: open the issue and click "Investigate".

| Severity | Investigated | Remembered in [x-ray](../lab-4/README.md) (lab 4) |
|---|---|---|
| High | At once | With facts |
| Medium: needs attention, but none of the above | When you click "Investigate" | With facts |
| Low: no action needed | When you click "Investigate" | One line, for 12 hours |

In the **reflection loop**, the reasoning model thinks about all open issues together, and writes the summary at the top of the issues pane. With x-ray it also reviews past issues and finds patterns in them. It cannot look into the cluster: finding causes is the job of an investigation. A pass runs every 30 minutes while there are open issues or new past ones (`--reflection-interval`). A new issue of high severity does not wait for that. A pass takes a few model requests.

The period is one hour because Kubernetes keeps events that long by default. To change it, add `--history=6h` or similar to `args` in [deploy/agent.yaml](deploy/agent.yaml). The page has no login and only answers on localhost. `make logs` follows the logs.

What the tools read, including pod logs, is sent to the model provider. On Gemini's free tier, Google also uses it to improve its products.

## Try it

In a second terminal, create a pod that cannot start:

```bash
make break
```

`broken` appears on the page within seconds, then counts as "need attention". It is in the namespace `default`, which [deploy/agent.yaml](deploy/agent.yaml) makes critical for this lab, so its severity is high and it is investigated at once. Open it to read the finding and to ask questions about it.

To see an issue of medium severity, create such a pod in another namespace. It is only investigated once you click "Investigate":

```bash
kubectl --context kind-lab -n shop run broken --image=nginx:no-such-tag
```

The agent logs `warning recorded` lines for `broken`, with a rising `count`, then a `verdict` line with `attention` from the decision model and the `severity`, and a `finding` line from the reasoning model. The text of the finding and the tool calls are on the page, and in the logs at debug level only.

## The lab task: find the correct image version

Agent Substrate's `atecontroller` is deployed with a version that was never released, so its image cannot be pulled:

```bash
make substrate
```

Like `broken`, it is investigated at once. The agent should see that the version does not exist, look up the real releases on GitHub, and name one to use. The finding for `ate-controller` is on the page, with the GitHub calls under "What the agent looked at". Compare it with the [releases](https://github.com/agent-substrate/substrate/releases). The agent only recommends a version: it cannot change the deployment.

In our run, it found that `v1.0.2` was never released, and suggested `v1.0.1` or `v1.1.0` (from an earlier version of the page):

![The finding for ate-controller: version v1.0.2 was never released, use v1.0.1 or v1.1.0](../docs/images/finding.jpg)

## Ask from another agent

The agent is also an MCP server, at `/mcp` on the same address as the page. Its read-only tools are:

- `get_issues`: what needs attention, with the findings; filtered by cluster, namespace, name, severity or state;
- `get_events`: all recent warnings, also of low severity; filtered by cluster, namespace, kind, name or reason;
- `get_health`: the number of open issues, what matters most and what to do first, and the patterns from the reflection loop;
- `get_services`: which service calls which, measured from real traffic in the last 24 hours, with request and error rates;
- `get_dependencies`: what one service depends on and what depends on it, up to 3 calls away;
- `get_usage`: requests, tokens and limits, by model;
- `get_version`.

Connect for example Claude Code:

```bash
claude mcp add --transport http cluster-triage http://triage.localhost/mcp
```

Then ask it "what is broken in my cluster?".

## Run it on your Mac

For quick code changes, run the agent outside the cluster, after one `make deploy`:

```bash
make run ARGS="--log-level debug"
```

The page is at http://localhost:8090. This stops the agent in the cluster, so that the two do not repeat each other's work, and forwards ports 8091 to 8093 to the MCP servers. If one of their pods restarts, its port-forward ends: run it again. Stop with Ctrl-C, and use `make deploy` to go back to the cluster.

## Watch more clusters

Add them to the `clusters` kubeconfig in [deploy/agent.yaml](deploy/agent.yaml), which the agent and the MCP server share. Move it to a Secret first if it will hold tokens, and use read-only accounts. `--contexts a,b` limits the agent to some of them.

## Use another model provider

The reasoning model can use any OpenAI-compatible endpoint, such as LiteLLM or a local Ollama. The model must support tool calls:

```bash
make run ARGS="--reasoning-provider openai --investigation-model qwen3 --reasoning-base-url http://localhost:11434/v1/"
```

The decision model must be a system one model, which returns probabilities instead of text, at an endpoint with OpenAI's Decisions API. A chat model cannot take its place:

```bash
make run ARGS="--decision-provider openai --decision-model gpt-6-luna --decision-base-url https://api.openai.com/v1/ --decision-api-key-env OPENAI_API_KEY"
```

`--reasoning-api-key-env` and `--decision-api-key-env` name the env vars that hold the keys, which can be in `.env`. Without them, these endpoints get no key. For the agent in the cluster, add the same flags to `args` in [deploy/agent.yaml](deploy/agent.yaml).

The settings say in their name what they are for. Each is a flag and an env var:

| Flag | Env var | For |
|---|---|---|
| `--decision-model` | `DECISION_MODEL` | Rating warnings |
| `--investigation-model` | `INVESTIGATION_MODEL` | Investigations and the chat |
| `--reflection-model` | `REFLECTION_MODEL` | The reflection loop; the same as for investigations if not set |
| `--reasoning-provider`, `--reasoning-base-url`, `--reasoning-api-key-env` | `REASONING_PROVIDER`, ... | Both reasoning models |
| `--reflection-interval` | `REFLECTION_INTERVAL` | How often the reflection loop runs |
| `--reflection-protect-facts` | `REFLECTION_PROTECT_FACTS` | How long it cannot drop facts |

If the agent is split, as in [part 3 of lab 4](../lab-4/README.md#3-the-reasoner-as-ax-tasks-that-sleep), the two reasoning models are set in [task.yaml](../lab-4/task.yaml).

## Limit the cost

Each investigation, reflection and chat question stops at `--reasoning-max-tool-calls` (default 10) and `--reasoning-max-model-calls` (default 8). The last model call can only give the answer. Searches of a saved tool result do not count, up to as many as there can be tool calls.

Of a tool result over `--reasoning-max-tool-result` bytes (default 16000), the model gets the start, and [searches the rest](../docs/adr/0019-large-tool-results.md) if it needs it.

## Settings

`go run ./cmd/agent -h` lists all settings. `--mode` can stay at `full` here; [lab 4](../lab-4/README.md#3-the-reasoner-as-ax-tasks-that-sleep) uses the others. Each flag can also be set by an env var of the same name in capitals, such as `REASONING_MAX_TOOL_CALLS=20` for `--reasoning-max-tool-calls`. For the agent in the cluster, put them in `.env` and run `make deploy`. A flag wins over an env var, so what is in `args` in [deploy/agent.yaml](deploy/agent.yaml) can only be changed there. The only exception is `KUBECONFIG`, which works as in `kubectl`.

The default model, `gemini-3.5-flash-lite`, was chosen for development because of its larger free quota. The stronger `gemini-4-hydrogen` allows only 20 free requests a day (seen on 2026-12-22), and an investigation takes about 3. Copies of a pod with the same warnings share one investigation. Your limits are in [AI Studio](https://aistudio.google.com/rate-limit). The agent forgets its findings when it restarts, so every `make deploy` investigates again. When the quota is used up, the page shows the error and the agent keeps retrying. To use another model, add `--investigation-model=<name>` to `args` in [deploy/agent.yaml](deploy/agent.yaml).

The agent also limits itself, so that it does not run into the quota. To change that, set the limits of a model in `.env` and run `make deploy`:

```
MODEL_LIMITS=gemini-3.5-flash-lite=rpm:10,tpm:200000,rpd:500 gemini-decision-1=rpm:60,rpd:2000
```

These are requests per minute, tokens per minute and requests per day. `*` as the name stands for all other models, and a limit that is 0 or left out is unlimited. At a limit per minute the agent waits, and at the limit per day it stops calling that model until midnight UTC. http://triage.localhost/#usage shows how much is used.

## Clean up

Run `make fix` to delete the failing workloads. The cluster itself belongs to the [platform](../platform/README.md).

## Test

```bash
make test
```
