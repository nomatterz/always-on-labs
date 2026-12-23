# Lab 2: cluster triage agent

An always-on agent that watches Kubernetes clusters, picks out the warnings that matter, and finds their cause. It only reads: it explains a problem and suggests a fix, but never changes anything.

## How it works

![Watch, decide, investigate, reflect: how a warning becomes a finding](../docs/images/pipeline.svg)

1. **Watch.** It receives the Warning events of the clusters and keeps one record per resource ([ADR 2](../docs/adr/0002-event-trigger.md)).
2. **Decide.** A decision model and fixed rules set the severity. It is a system one model: made for quick, cheap decisions, not for reasoning. They also look at which services depend on the broken one ([ADR 6](../docs/adr/0006-two-stage-model-pipeline.md), [ADR 14](../docs/adr/0014-service-map.md)).
3. **Investigate.** For high severity, a reasoning model looks for the cause at once, and for the others when you click "Investigate", with read-only Kubernetes, GitHub and Tempo tools ([ADR 8](../docs/adr/0008-read-only-mcp-tools.md), [ADR 15](../docs/adr/0015-traces-for-investigations.md)).
4. **Reflect.** From time to time the reasoning model reviews all past and open issues together. It finds patterns, and says what matters most now.

Here all of this runs in one pod. [Lab 4](../lab-4/README.md) adds a memory and sandboxes.

Open [logic.html](logic.html) in a browser for the full flow with all rules, and [interfaces.html](interfaces.html) for the parts that can be replaced.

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
| Problems of medium and low severity are only investigated when someone clicks "Investigate" | [ADR 6](../docs/adr/0006-two-stage-model-pipeline.md) |
| It recommends fixes but cannot apply them | [ADR 8](../docs/adr/0008-read-only-mcp-tools.md) |
| What it reads, including pod logs, goes to the model provider | [ADR 8](../docs/adr/0008-read-only-mcp-tools.md) |
| The web page has no login, so it is only for a local test cluster | [ADR 9](../docs/adr/0009-embedded-web-ui.md) |
| The map only shows connections used in the last 24 hours | [ADR 14](../docs/adr/0014-service-map.md) |
| Voice works only with Gemini, and only while everything runs in one pod | [ADR 18](../docs/adr/0018-voice.md) |

## Run

Start the [platform](../platform/README.md) first. The agent only needs its cluster and gateway (`make up gateway` there), not the monitoring or the shop. The commands below run in `lab-2`; `make` lists them all. To change or test the code, also install Go with `brew install go`.

Put your keys in `lab-2/.env`, which Git ignores:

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

Run `make deploy` again after changing the code or `.env`. `make logs` follows the logs.

## The web page

```bash
make ui
```

This opens http://triage.localhost, which only works on this Mac:

| Pane | What it shows |
|---|---|
| **Activity** | What each part of the agent did in the last hour. Select a part of a bar to list those problems |
| **Issues** | Whether things get better or worse: what is open, new or over, a chart, and what matters most now |
| **Events** | The last 500 warning events, and what the agent did about each |
| **Map** | Which service calls which, measured from real traffic. Click a dot for call rates and issues |
| **Chat** | Answers questions such as "what is broken right now?" or "what depends on payment?" |
| **Usage** | Requests and tokens of each model, next to their limits |

An issue has a severity, which decides what happens:

| Severity | Which problems | Investigated |
|---|---|---|
| High | Ongoing ones of a node, in a critical namespace, of at least 5 pods in one namespace, or that affect users or other services | At once |
| Medium | Others that need attention | When you click "Investigate" |
| Low | No action needed | When you click "Investigate" |

It is **resolved** once Kubernetes says that the resource is gone, or healthy and without warnings for 2 minutes. If the resource does not report its health, the issue **went quiet** 15 minutes after its last warning.

"Ask about this" on an issue opens the chat with that issue. "Talk" starts a spoken conversation, which needs Chrome or another browser that trusts `.localhost` with the microphone.

To see every prompt, tool call and token of the agent, open http://phoenix.localhost and choose the project `triage-agent`.

## Try it

In a second terminal, create a pod that cannot start:

```bash
make break
```

`broken` appears on the page within seconds. It is in the namespace `default`, which [deploy/agent.yaml](deploy/agent.yaml) makes critical for this lab, so it is investigated at once. Open it to read the finding.

In another namespace, such a pod has medium severity. It is only investigated once you click "Investigate":

```bash
kubectl --context kind-lab -n shop run broken --image=nginx:no-such-tag
```

Delete that one yourself, as `make fix` only deletes what `make break` and `make substrate` created:

```bash
kubectl --context kind-lab -n shop delete pod broken
```

## The lab task: find the correct image version

Agent Substrate's `atecontroller` is deployed with a version that was never released, so its image cannot be pulled:

```bash
make substrate
```

The agent should see that the version does not exist, look up the real [releases](https://github.com/agent-substrate/substrate/releases) on GitHub, and name one to use. The GitHub calls are under "What the agent looked at".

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

The three models are set apart:

| Flag | For |
|---|---|
| `--decision-model` | Rating warnings |
| `--investigation-model` | Investigations and the chat |
| `--reflection-model` | The reflection loop; the same as for investigations if not set |

## Limit the cost

| Setting | What it limits |
|---|---|
| `--reasoning-max-tool-calls` (10), `--reasoning-max-model-calls` (8) | One investigation, reflection or chat question |
| `--reasoning-max-tool-result` (16000 bytes) | What the model gets of a tool result at once. It can [search the rest](../docs/adr/0019-large-tool-results.md) |
| `MODEL_LIMITS` | Requests per minute (`rpm`), tokens per minute (`tpm`) and requests per day (`rpd`) of each model |

For example, in `.env`:

```
MODEL_LIMITS=gemini-3.5-flash-lite=rpm:10,tpm:200000,rpd:500 gemini-decision-1=rpm:60,rpd:2000
```

`*` as the name stands for all other models. At a limit per minute the agent waits, and at the limit per day it stops calling that model until midnight UTC ([ADR 17](../docs/adr/0017-model-limits.md)).

The free tier of Gemini has its own limits, which you see in [AI Studio](https://aistudio.google.com/rate-limit). On 23 December 2026 it allowed 500 requests a day for the default model `gemini-3.5-flash-lite`, and 20 for the stronger `gemini-4-hydrogen`. An investigation takes about 3. The agent forgets its counts and findings when it restarts, so each `make deploy` investigates open problems of high severity again.

On the free tier, Google also uses what is sent to improve its products.

## Settings

`go run ./cmd/agent -h` lists all settings. Each flag can also be set by an env var of the same name in capitals, such as `REASONING_MAX_TOOL_CALLS=20` for `--reasoning-max-tool-calls`.

For the agent in the cluster, put env vars in `.env` and run `make deploy`. A flag wins over an env var, so what is in `args` in [deploy/agent.yaml](deploy/agent.yaml) can only be changed there.

## Clean up

Run `make fix` to delete the failing workloads. The cluster itself belongs to the [platform](../platform/README.md).

## Test

```bash
make test
```
