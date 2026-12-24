# Lab 5: workflows with Temporal

![Lab 5 added the namespace temporal](../docs/images/lab-5.svg)

## What we added

| What | How | What it brings |
|---|---|---|
| Investigations and reflections as workflows | The loop of the agent is the workflow. Each time that it thinks (a model call) or acts (a tool call) is a step, which Temporal keeps | After a restart, the work goes on, and no finished call is paid for again |
| Schedules | "Status in 5 minutes" or "status every 10 minutes", in the chat or on a page | The clusters are assessed at that time, also if the agent restarts before. A repeated one only calls the model if something changed |

### Work goes on after a restart

![The investigator has checked the pod when it stops. A new one gets the finished steps from Temporal and goes on with the traces](../docs/images/resume.svg)

### Schedules

![You ask in the chat, Temporal keeps the schedule, the always-on pod wakes the investigator at that time, and its answer appears in the chat](../docs/images/status.svg)

Why like this, and why these workflows: [ADR 12](../docs/adr/0012-lab-5-temporal-workflows.md).

## Requirements

Start the [platform](../platform/README.md#start), and run `make watcher TEMPORAL=1` in [agent](../agent/README.md#run).

| Requirement | Done | Check it |
|---|---|---|
| Try to reproduce the demo | **Not run.** We used it as the reference for our design: [what is the same and what is not](../docs/adr/0001-build-our-own-triage-agent.md#compared-with-the-mentors-agent) | |
| Implement any Temporal workflow | Investigations and reflections: [code](../agent/internal/durable/durable.go) | `make break`: a workflow `investigation/...` at http://temporal.localhost, with each call as a step |
| Or "status in 5 minutes" | Also done, once or repeated: [code](../agent/internal/durable/schedule.go) | Ask the chat: "give me a status in 5 minutes". It is at http://triage.localhost/#schedules |
| Choose the workflows that suit our tasks best | [Which ones, and why](../docs/adr/0012-lab-5-temporal-workflows.md#which-workflows-and-why) | |

`make watcher` turns Temporal off again.

## How we tested

We did not run the demo. Instead, we tested Temporal with our own agent. In the cluster with a real model, mostly one run each, so these are examples and not measurements.

### Does the work go on?

| What we tried | What happened | What we did |
|---|---|---|
| Kill the agent in the middle of an investigation | A new sandbox finished the same workflow run. The finished steps were not repeated | |
| Restart the agent after an investigation | It used the finding again, without a model call | |
| The quota of the model is used up (error 429) | The finished steps stayed, and the next one was tried again and again. But the workflow was open for an hour, also when its problem was long over | It ends after 15 minutes now |
| Look at what still runs after a test | A workflow that nobody waited for went on, and its model calls were missing in our count, so our daily limit did not see them | Each workflow has a queue of its own, and only the one that waits for it does its steps |
| The model is overloaded (error 503), without Temporal | The whole investigation started again after half a minute | With Temporal, only the failed step is tried again |

### Do schedules work?

| What we tried | What happened | What we did |
|---|---|---|
| "Give me a status in 2 minutes" in the chat | The answer came 4 seconds after its time | |
| Restart the agent while a status is scheduled | It came on time. Restarted only seconds before, it came a minute late | The agent waits a minute after its start, until it knows again what is broken. Otherwise it could say "all is fine" |
| "Status every 2 minutes for 1 hour", then "cancel it" | Both understood by the chat, and shown on the page | |

### Can it be turned off?

| What we tried | What happened | What we did |
|---|---|---|
| All four ways to run it: in one pod or in sandboxes, each with and without Temporal | All work | One command for each |

### Automated

`go test ./internal/durable` in `agent`, a part of `make test`, needs no cluster and costs nothing: it uses a real Temporal and a fake model. Each test checks one behavior, such as:

- After a restart, the pod is not read a second time.
- After a restart, the agent asks the model exactly the same. This found a mistake: "1 minute ago" became "1 minute and 12 seconds ago", as we took the time from the clock and not from the workflow.
- After an update with other steps, the investigation starts again instead of going wrong.
- If Temporal does not answer, the agent works without it.
- Several investigations can run one after the other in one pod. This found a mistake: the first one closed the connection to the Kubernetes tools, which the next one still needed. In sandboxes, we would never have seen it.

### Not tested

A restart of Temporal itself, and in the cluster, a repeated status while nothing changes.
