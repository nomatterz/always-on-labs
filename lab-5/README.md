# Lab 5: workflows that go on after a restart

The same [agent](../agent/README.md) as in [lab 4](../lab-4/README.md). Three things are now workflows in [Temporal](https://temporal.io): investigations, reflections, and a status that you schedule for later.

![Lab 5 added the namespace temporal](../docs/images/lab-5.svg)

If the agent stops in the middle, nothing that is finished is done or paid for again:

![The investigator has checked the pod when it stops. Started again, it gets the finished steps from Temporal and goes on with the traces](../docs/images/resume.svg)

You can also schedule a status. The chat answers at once, and the clusters are assessed at the time that you named, also if the agent restarts before that:

![You ask in the chat, Temporal keeps the schedule, the always-on pod wakes the investigator at that time, and its answer appears in the chat](../docs/images/status.svg)

## Run

Start the [platform](../platform/README.md) with `make all`, and put your keys in `agent/.env`. All commands run in `agent`.

| Requirement | Command | What you should see |
|---|---|---|
| A Temporal workflow | `make durable`, then `make break` | A workflow `investigation/...` at http://temporal.localhost, with each call of the model and the tools as a step |
| It survives a restart | `kubectl --context kind-lab -n triage delete pod -l app=triage-agent` while it runs | The same workflow with the same run ID, and its finished steps are not repeated |
| Status in 5 minutes | `make ui`, then ask in the chat: "give me a status in 5 minutes" | It is on the page "Schedules", and 5 minutes later the answer is there and in the chat |
| The same again and again | "status every 10 minutes", or the form on that page | The next time, and a new answer when the open issues changed. It goes on until you cancel it or for as long as you say |
| Turn it off | `make watcher` | No new workflows |
| Without sandboxes | `make full TEMPORAL=1`, or `make full` without Temporal | The same agent in one pod |

`go test ./internal/durable` shows the same without a cluster and without paid model calls: it starts its own Temporal, stops the agent in the middle of an investigation, and checks that the pod is read only once.

The agent also got a gateway of its own, through which it reaches Temporal and [all others](../platform/README.md#gateways), as in the demo.

## The course demo

We used it as the reference for the design and did not run it.

| In the demo | In our agent |
|---|---|
| Sub-agents `rca` and `reflection`, each with its own task queue | The same: a sandbox and a queue for each investigation and each reflection |
| The agent loop is the workflow, each call of a model or a tool is a step | The same |
| The same question joins the job that is running | The same, and a finding that is less than an hour old is used again |
| `reasoning` sub-agent, which turns patterns into knowledge | No, our reflection already writes the patterns |
| `watch`: a timer in the always-on pod, which wakes a sub-agent to check every 5 minutes | The same way, once or repeated, as you ask for it. A repeated one asks the model only if the open issues changed |
| Chat rooms between the agent and its sub-agents | No, the web page has a chat and shows the results |

[ADR 12](../docs/adr/0012-lab-5-temporal-workflows.md) says why.
