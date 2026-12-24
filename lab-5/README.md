# Lab 5: workflows with Temporal

![Lab 5 added the namespace temporal, and a gateway for the agent](../docs/images/lab-5.svg)

## What we added

| What | How | What it brings |
|---|---|---|
| Investigations and reflections as workflows | The loop of the agent is the workflow. Each time that it thinks (a model call) or acts (a tool call) is a step, which Temporal keeps | After a restart, the work goes on, and no finished call is paid for again |
| Schedules | "Status in 5 minutes" or "status every 10 minutes", in the chat or on a page | The clusters are assessed at that time, also if the agent restarts before. A repeated one only calls the model if something changed |
| A gateway for the agent | It reaches everything through [agentgateway](../platform/README.md#gateways) | One place that sees and limits what the agent calls |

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

| Test in the cluster | Result |
|---|---|
| The agent is killed in the middle of an investigation | A new sandbox finished the same workflow run, after the steps that were done |
| The agent is restarted while a status is scheduled | The status came |
| The model is overloaded (error 503) | Without Temporal, the investigation started again after half a minute. With Temporal, only the failed step is tried again |

`go test ./internal/durable` in `agent` checks the same with a real Temporal and a fake model. It needs no cluster and costs nothing.
