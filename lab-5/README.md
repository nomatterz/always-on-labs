# Lab 5: workflows that go on after a restart

The same [agent](../agent/README.md) as in [lab 4](../lab-4/README.md). Its investigations and reflections are now workflows in [Temporal](https://temporal.io).

![Lab 5 added the namespace temporal](../docs/images/lab-5.svg)

If the agent stops in the middle, nothing that is finished is done or paid for again:

![The investigator has checked the pod when it stops. Started again, it gets the finished steps from Temporal and goes on with the traces](../docs/images/resume.svg)

## Run

Start the [platform](../platform/README.md) with `make all`, and put your keys in `agent/.env`. All commands run in `agent`.

| Requirement | Command | What you should see |
|---|---|---|
| A Temporal workflow | `make durable`, then `make break` | A workflow `investigation/...` at http://temporal.localhost, with each call of the model and the tools as a step |
| It survives a restart | `kubectl --context kind-lab -n triage delete pod -l app=triage-agent` while it runs | The same workflow with the same run ID, and its finished steps are not repeated |
| Turn it off | `make watcher` | No new workflows |

`go test ./internal/durable` shows the same without a cluster and without paid model calls: it starts its own Temporal, stops the agent in the middle of an investigation, and checks that the pod is read only once.

## The course demo

We used it as the reference for the design and did not run it.

| In the demo | In our agent |
|---|---|
| Sub-agents `rca` and `reflection`, each with its own task queue | The same: `investigator` and `reflector` |
| The agent loop is the workflow, each call of a model or a tool is a step | The same |
| The same question joins the job that is running | The same, and a finding that is less than an hour old is used again |
| `reasoning` sub-agent, which turns patterns into knowledge | No, our reflection already writes the patterns |
| `watch`, which checks every 5 minutes whether a problem is over | No, Kubernetes tells our agent at once |
| Chat rooms between the agent and its sub-agents | No, results are on the web page |

[ADR 12](../docs/adr/0012-lab-5-temporal-workflows.md) says why.
