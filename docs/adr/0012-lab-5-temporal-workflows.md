# 12. Lab 5: investigations, reflections and schedules as Temporal workflows

- Status: Accepted
- Date: 2026-12-24

## Context

An investigation makes several calls of a model and of tools, one after the other. If the agent stops after it has checked the pod but not the traces, it starts from the beginning: it is slower, and we pay for the same calls again. The same holds for a reflection. And a job for later, such as "status in 5 minutes", is lost if only a timer in the agent knows about it.

The course demo, the mentor's agent, solves this with Temporal. We use it as the reference.

## Decision

- **Each investigation and each reflection is a workflow, and each call of a model or a tool in it is a step.** ADK still decides what to do next. After a restart, Temporal runs the workflow again from the start and gives it the results of the finished steps. This is the design of the demo, with the same library, `go.temporal.io/googleadk`.
- **`internal/durable` wraps the reasoner.** Its functions `Investigate` and `Reflect` look the same as those of the reasoner, so the rest of the agent does not know which one it has.
- **"Status in 5 minutes" is a schedule**, and each schedule is a workflow. At its time, it asks the investigator how the clusters are then, the same way as the chat does. The always-on pod runs it, because somebody has to wake the sandbox. One adds it in the chat, as in the demo, or on the page "Schedules".
- **It can be repeated**, such as "every 10 minutes". Then the workflow goes back to waiting, like the loops of the demo. Code compares the open issues with those of the last assessment, and only calls the model if they changed.
- **There are no hidden limits.** A person chooses how often and how long. The page shows every schedule with its next time, its last result, what it can cost at most, and a button to cancel it. The limits per model still hold ([ADR 17](0017-model-limits.md)). We first stopped a repeated one after 30 assessments, but that ends it just when the cluster is unstable.
- **One setting, `--temporal-address`, turns it on.** Without it, the agent never contacts Temporal. If Temporal does not answer, the agent logs a warning and works without it.
- **Each workflow has a task queue of its own**, as in the demo. Its steps are done in the sandbox that waits for it, and by nobody if nobody waits. So a workflow that was given up makes no more model calls, and a reflection never reaches the cluster.
- **A workflow is named after what it is about.** After a restart, the agent joins the one that is running. It uses a finding from the last hour again, unless a person asks or there is a new kind of warning.

## Which workflows, and why

| Workflow of the demo | Ours | Why |
|---|---|---|
| Investigation (`rca`) | Yes | It has the most steps, and restarts hurt it most |
| Reflection | Yes | One pass is large, so doing it again costs the most tokens |
| Loop, which starts a pass every 10 minutes | No | Our reflection wakes when issues change. What it still has to do is in the memory, so a restart does not lose it |
| Reasoning, which turns patterns into knowledge | No | Our reflection already writes patterns that investigations use |
| Watch, which checks a problem every 5 minutes | As a status, only if asked for | Our code already checks each open problem once a minute, without a model ([ADR 2](0002-event-trigger.md)), so it needs no watch of its own |

Chat and voice are not workflows: someone waits for the answer, and asks again if it fails.

## Other differences from the demo

- **No chat rooms.** The demo uses Matrix to show what the agents tell each other. Our web page has a chat and shows the results.
- **The chat has a sandbox too**, one that sleeps between questions. In the demo, the always-on agent answers itself.
- **A model that is down is tried again until the workflow is 15 minutes old**, with up to 5 minutes between attempts. The demo gives up after 4 attempts, but then the finished steps are lost, which we want to avoid. A request that the model rejects as wrong is not repeated.
- **After an update with other steps, a running workflow fails and starts again.** The demo tests new code against saved histories, so that long watches survive an update. Our workflows take minutes.

## Consequences

- If a problem is over before its cause is found, its workflow stays open for up to 15 minutes, but does nothing.
- Workflow code must do the same each time that it runs. So it takes the time from the workflow, not from the clock.
- A step that was cut off in the middle runs again, so one model call can be paid for twice. Tools can be repeated, because they only read.
- The result of a step can have at most 2 MB. A larger tool result fails, and the model is told so.
- The library is made for an older ADK, so `internal/reasoning` adds one missing method to its model.
- The page shows schedules that ended for a day. Nobody is told while it is closed.
- The model in the chat reads text that anyone can write to, which could make it add a schedule. The page shows it, and the limits per model hold. The tools are not at `/mcp`.
- An assessment is one step. If the agent restarts in the middle of it, its 2 or 3 model calls are made again.
- The Schedules of Temporal itself could also repeat a status. But each time is then a workflow of its own, and what the last one saw has to be passed on in another way.
- If the agent is off when a schedule is due, it runs when the agent is back. Times that were missed are not made up for. After a start, it waits a minute, until the agent knows again what is broken.
- Temporal sees all prompts and tool results, and keeps them for a day. Ours is a development server in one pod without a login. A NetworkPolicy only lets the agent and the web gateway reach it.
