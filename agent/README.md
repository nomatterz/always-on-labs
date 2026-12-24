# The agent

An always-on agent that watches Kubernetes clusters, picks out the warnings that matter, and finds their cause. It only reads: it explains a problem and suggests a fix, but never changes anything.

## How it works

![Watch, decide, investigate, reflect: how a warning becomes a finding](../docs/images/pipeline.svg)

1. **Watch.** It receives the Warning events of the clusters and keeps one record per resource.
2. **Decide.** A decision model and fixed rules set the severity. It is a system one model: made for quick, cheap decisions, not for reasoning. This is a single call, not an agent.
3. **Investigate.** For high severity, a ReAct agent looks for the cause at once, and for the others when you click "Investigate". In a loop, a reasoning model thinks, calls a tool, looks at the result, and decides what to do next, until it submits a finding. By default, it has at most 8 model calls and 10 tool calls.
4. **Reflect.** A second ReAct agent looks back at the whole system. It reviews all past and open issues together and looks after the memory: it finds patterns, corrects or merges old ones, and drops facts that are no longer needed. At the end it says what matters most now. It never looks for the cause of a single problem.

Why: [ADR 6](../docs/adr/0006-two-stage-model-pipeline.md) for this flow, [ADR 20](../docs/adr/0020-memory-in-x-ray.md) for the memory, and [all others](../docs/adr/README.md).

## The code

Each package in `internal` has one job:

| Package | Job | Can be replaced |
|---|---|---|
| `watcher` | Gets warnings from Kubernetes | |
| `store` | Keeps the issues, in memory | |
| `decision` | Asks the decision model, and sets the severity | Any model with OpenAI's Decisions API |
| `pipeline` | Decides what happens when | |
| `reasoning` | The ReAct agents: they investigate, reflect and answer the chat. The only one that uses ADK | Any model with an OpenAI-compatible API |
| `durable` | Runs this work in Temporal | Can be off |
| `sandbox` | Makes and suspends sandboxes. The only one that uses AX | Can be off |
| `jobs` | Hands work to the reasoner in a sandbox | |
| `memory`, `xray` | Saves facts and patterns, and gives them to investigations | Can be off |
| `lookup` | Asks Kubernetes what is wrong with an object | |
| `servicemap` | Knows which service calls which | Any source of connections |
| `usage` | Counts model calls, and keeps the limits | |
| `web`, `voice`, `mcpserver` | The page, speech, and the tools for other agents | |
| `tracing` | Records what the agent did, for Phoenix | |

## Its tools

The agents look at everything over MCP. All these tools only read, except those that add or cancel a schedule:

| MCP server | For | Runs | Used by |
|---|---|---|---|
| [Kubernetes](deploy/kubernetes-mcp.yaml) | Objects, events and logs of the cluster | Its own pod | Investigations, chat |
| [GitHub](deploy/github-mcp.yaml) | Which versions of a software were released | Its own pod | Investigations, chat |
| Tempo | Which calls of a service fail. Only one of its tools, as the others return whole traces ([ADR 15](../docs/adr/0015-traces-for-investigations.md)) | Built into Tempo | Investigations, chat |
| x-ray | Earlier problems, and which services belong together. Two tools, which only search | Built into x-ray | All three |
| The agent itself | The issues that it knows now, and the schedules | In the agent | Chat |

## Run

Start the [platform](../platform/README.md) first. Then put your keys in `agent/.env`, which Git ignores:

```
GEMINI_API_KEY=...
GITHUB_TOKEN=...
```

For `GITHUB_TOKEN`, create a [fine-grained token](https://github.com/settings/personal-access-tokens/new) with access to "Public repositories (read-only)" and no other permissions. Without it, the agent has no GitHub tools.

Start with `make deploy`: the agent in one pod, and the MCP servers for Kubernetes and GitHub. With a memory in x-ray, there are four ways:

| | Everything in one pod | A sandbox for each investigation |
|---|---|---|
| **Without Temporal** | `make full` | `make watcher` |
| **With Temporal** | `make full TEMPORAL=1` | `make watcher TEMPORAL=1` |

With Temporal, it goes on after a restart, and one can schedule a status. Each command works from any other state.

`make build PLATFORMS=linux/arm64,linux/amd64` builds the image for ARM and Intel. Docker does all of it, so Go is not needed.

Then open the page with `make ui`. `make` lists all other commands.

## The web page

http://triage.localhost only works on this Mac.

| Pane | What it shows |
|---|---|
| **Activity** | What each part of the agent did in the last hour |
| **Issues** | Whether things get better or worse, and what matters most now |
| **Events** | The last 500 warning events, and what the agent did about each |
| **Map** | Which service calls which, measured from real traffic |
| **Schedules** | When the agent assesses the clusters because somebody asked for it, and what it found. One can add and cancel them. Needs Temporal |
| **Chat** | Answers questions such as "what is broken right now?", also spoken |
| **Usage** | Requests and tokens of each model, next to their limits |

An issue has a severity, which decides what happens:

| Severity | Which problems | Investigated |
|---|---|---|
| High | Ongoing ones of a node, in a critical namespace, of at least 5 pods in one namespace, or that affect users or other services | At once |
| Medium | Others that need attention | When you click "Investigate" |
| Low | No action needed | When you click "Investigate" |

It is **resolved** once Kubernetes says that the resource is gone, or healthy and without warnings for 2 minutes. If the resource does not report its health, the issue **went quiet** 15 minutes after its last warning.

Every prompt, tool call and token of the agent is at http://phoenix.localhost, in the project `triage-agent`.

## For other agents

The agent is also a read-only MCP server, at http://triage.localhost/mcp. Its tools are `get_issues`, `get_events`, `get_health`, `get_services`, `get_dependencies`, `get_usage` and `get_version`. Only our own chat can also change schedules.

## Settings

`go run ./cmd/agent -h` lists all settings. Each flag can also be set by an env var of the same name in capitals, such as `LOG_LEVEL` for `--log-level`. In the cluster, put env vars in `.env` and deploy again. A flag wins over an env var, so what is in `args` in [deploy/agent.yaml](deploy/agent.yaml) can only be changed there. The models and API keys of the sandboxes are in [deploy/ax/sandboxes](deploy/ax/sandboxes).

| To change | Set |
|---|---|
| The models | `--decision-model`, `--investigation-model` (also for the chat), `--reflection-model` |
| The provider of the reasoning model | `--reasoning-provider=openai` with `--reasoning-base-url`, for any OpenAI-compatible endpoint. The model must support tool calls |
| The provider of the decision model | `--decision-provider=openai` with `--decision-base-url`, for an endpoint with OpenAI's Decisions API. A chat model cannot take its place |
| Their keys | `--reasoning-api-key-env`, `--decision-api-key-env`: the name of the env var with the key |
| What is of high severity | `--critical-namespaces`, `--blast-radius` |
| Whether work goes on after a restart | `--temporal-address`. Empty means off |
| How many problems are investigated at once | `--parallel-investigations` |
| The clusters | The `clusters` kubeconfig in [deploy/agent.yaml](deploy/agent.yaml). Move it to a Secret if it will hold tokens |
| The cost of one investigation or question | `--reasoning-max-tool-calls`, `--reasoning-max-model-calls`, `--reasoning-max-tool-result` |
| The use of each model | `MODEL_LIMITS`, such as `gemini-3.5-flash-lite=rpm:10,tpm:200000,rpd:500`: requests and tokens per minute, and requests per day. `*` stands for all other models |

The free tier of Gemini has [its own limits](https://aistudio.google.com/rate-limit). On 23 December 2026 it allowed 500 requests a day for `gemini-3.5-flash-lite`, the default, and 20 for `gemini-4-hydrogen`. An investigation takes about 3. The agent forgets its counts and findings when it restarts, so each deployment investigates open problems of high severity again. With Temporal, it uses findings from the last hour again.

## Key limitations

| Limitation | Why |
|---|---|
| It only notices problems that cause a Warning event | [ADR 2](../docs/adr/0002-event-trigger.md) |
| "Resolved" and "went quiet" do not prove a fix | [ADR 2](../docs/adr/0002-event-trigger.md) |
| Problems of medium and low severity are only investigated when someone clicks "Investigate" | [ADR 6](../docs/adr/0006-two-stage-model-pipeline.md) |
| It recommends fixes but cannot apply them | [ADR 8](../docs/adr/0008-read-only-mcp-tools.md) |
| What it reads, including pod logs, goes to the model provider. On Gemini's free tier, Google also uses it to improve its products | [ADR 8](../docs/adr/0008-read-only-mcp-tools.md) |
| The web page has no login, so it is only for a local test cluster | [ADR 9](../docs/adr/0009-embedded-web-ui.md) |
| The map only shows connections used in the last 24 hours | [ADR 14](../docs/adr/0014-service-map.md) |
| Voice works only with Gemini, in Chrome, and while everything runs in one pod | [ADR 18](../docs/adr/0018-voice.md) |
| A restart loses its findings, except for the last hour with Temporal; the memory keeps the facts | [ADR 20](../docs/adr/0020-memory-in-x-ray.md), [ADR 12](../docs/adr/0012-lab-5-temporal-workflows.md) |
