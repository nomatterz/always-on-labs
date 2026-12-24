# 1. Build our own cluster triage agent in Go

- Status: Accepted
- Date: 2026-12-22, comparison added on 2026-12-24

## Context

The course ships a working agent, [triageagent-dev/alwayson](https://github.com/triageagent-dev/alwayson). Running it as is would pass the labs but teach little about controllers, model pipelines or MCP.

## Decision

We build our own always-on cluster triage agent in Go, because Kubernetes and its client library are written in it, and one static binary makes a small image that starts fast. The course repo is a reference only: we read it, but do not fork, import or copy it.

One agent carries through the three certificate labs: built in lab 2, run in the cluster in lab 4, extended with workflows in lab 5.

## Compared with the mentor's agent

We read its [code](https://github.com/triageagent-dev/alwayson) and the report of the demo, and did not run it.

**The same**

| Part | In both |
|---|---|
| Always-on pod | Watches events, uses a small decision model, starts sub-agents, holds the timers |
| Sub-agents | ReAct agents built with ADK. A new AX sandbox for each job, suspended afterwards; the 10 newest are kept to look at |
| Temporal | The agent loop is the workflow, each call of a model or a tool is a step, each job has its own queue. The same question joins the job that is running |
| Memory | x-ray. Reflection looks back at past problems and finds patterns |
| Access | The sandbox has no real keys, and reaches other services through agentgateway |

**Different on purpose**

| Mentor | Ours | Why |
|---|---|---|
| Investigates when a person asks | At once if it is severe | Nobody has to notice it first |
| A service map that was prepared beforehand | A map measured from traffic | It is never outdated ([ADR 14](0014-service-map.md)) |
| Saves the reports of investigations | Saves only facts and patterns | A wrong cause would mislead the next one ([ADR 20](0020-memory-in-x-ray.md)) |
| Rooms in Matrix | A web page | Fewer parts, the same results ([ADR 9](0009-embedded-web-ui.md)) |
| A third sub-agent, for knowledge | Reflection does it | Fewer model calls |
| The always-on pod answers the chat | A sandbox that sleeps between questions | The chat reads logs too, so it should not have keys either |

**What we do not have:** a first hypothesis while the investigation still runs, messages to a running sub-agent, tests with saved workflow histories, TLS inside the cluster, and a stop of all model calls while nobody records their traces.

## Consequences

- We own every part and can explain it, at the cost of more work than deploying the reference.
- Lab 2 choices must already suit labs 4 and 5 (see [ADR 10](0010-repo-layout.md)).
