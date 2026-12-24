# 12. Lab 5: investigations, reflections and a later status as Temporal workflows

- Status: Accepted
- Date: 2026-12-24

## Context

An investigation makes several calls of a model and of tools, one after the other. If the agent stops after it has checked the pod but not the traces, it starts from the beginning: it is slower, and we pay for the same calls again. The same holds for a reflection. And a job for later, such as "status in 5 minutes", is lost if only a timer in the agent knows about it.

The course demo, the mentor's agent, solves this with Temporal. We use it as the reference.

## Decision

- **Each investigation and each reflection is a workflow, and each call of a model or a tool in it is a step.** ADK still decides what to do next. After a restart, Temporal runs the workflow again from the start and gives it the results of the finished steps. This is the design of the demo, with the same library, `go.temporal.io/googleadk`.
- **`internal/durable` wraps the reasoner.** Its functions `Investigate` and `Reflect` look the same as those of the reasoner, so the rest of the agent does not know which one it has.
- **"Status in 5 minutes" schedules an assessment.** The chat answers at once. In 5 minutes, a workflow asks the investigator how the clusters are then, the same way as the chat does. The chat model schedules it with a tool, as in the demo. The always-on pod runs it, because somebody has to wake the sandbox when the time comes.
- **It can be repeated**, such as "every 10 minutes". That is the same workflow, which goes back to waiting, like the loops of the demo. So there is one job to cancel. Code compares the open issues with those of the last assessment, and only calls the model if they changed.
- **A repeated status ends** after 8 hours or 30 assessments, which are about 100 model calls. The time between two is up to the user, as looking costs nothing.
- **There is one status at a time.** The model that schedules it reads text that anyone can write to, and must not be able to fill the future with paid work. The tool is only for our own chat, not at `/mcp`.
- **One setting, `--temporal-address`, turns it on.** Without it, the agent never contacts Temporal. If Temporal does not answer, the agent logs a warning and works without it.
- **Each sub-agent does its own steps**, on a task queue of its own: `investigation` or `reflection`. So the reflector still never reaches the cluster.
- **A workflow is named after what it is about.** After a restart, the agent joins the one that is running. It uses a finding from the last hour again, unless a person asks or there is a new kind of warning.

## Which workflows, and why

| Workflow of the demo | Ours | Why |
|---|---|---|
| Investigation (`rca`) | Yes | It has the most steps, and restarts hurt it most |
| Reflection | Yes | One pass is large, so doing it again costs the most tokens |
| Loop, which starts a pass every 10 minutes | No | Our reflection wakes when issues change. What it still has to do is in the memory, so a restart does not lose it |
| Reasoning, which turns patterns into knowledge | No | Our reflection already writes patterns that investigations use |
| Watch, which checks a problem every 5 minutes | As a status, only if asked for | Kubernetes tells the agent at once when a problem is over ([ADR 2](0002-event-trigger.md)), so it needs no watch of its own |

Chat and voice are not workflows: someone waits for the answer, and asks again if it fails.

## Other differences from the demo

- **No chat rooms.** The demo uses Matrix to show what the agents tell each other. Our web page has a chat and shows the results.
- **Two fixed sandboxes that sleep**, not a new one for each job ([ADR 11](0011-lab-4-in-cluster-and-ax.md)).
- **A model that is down is tried again until the workflow is 15 minutes old**, with up to 5 minutes between attempts. The demo gives up after 4 attempts, but then the finished steps are lost, which we want to avoid. A request that the model rejects as wrong is not repeated.
- **After an update with other steps, a running workflow fails and starts again.** The demo tests new code against saved histories, so that long watches survive an update. Our workflows take minutes.

## Consequences

- If a problem is over before its cause is found, its workflow can stay open for up to 15 minutes. Its model calls count towards the limits ([ADR 17](0017-model-limits.md)), and it makes none while its sandbox sleeps.
- Workflow code must do the same each time that it runs. So it takes the time from the workflow, not from the clock.
- A step that was cut off in the middle runs again, so one model call can be paid for twice. Tools can be repeated, because they only read.
- The result of a step can have at most 2 MB. A larger tool result fails, and the model is told so.
- The library is made for an older ADK, so `internal/reasoning` adds one missing method to its model.
- The answer of a status is on the chat page, also if that was closed meanwhile, until the next status or for a day. Nobody is told while the page is closed.
- An assessment is one step. If the agent restarts in the middle of it, its 2 or 3 model calls are made again.
- Schedules of Temporal could also repeat a status. But they are another kind of object, with its own way to cancel it and to find its results.
- A status that is due while the agent is off comes up to an hour late, with its real time. After a start, it waits a minute, until the agent knows again what is broken.
- Temporal sees all prompts and tool results, and keeps them for a day. Ours is a development server in one pod without a login. A NetworkPolicy only lets the agent and the web gateway reach it.
