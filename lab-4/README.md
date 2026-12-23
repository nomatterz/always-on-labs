# Lab 4: the agent with a memory, in the cluster and in a sandbox

This folder covers two labs: the one on x-ray's memory (part 1), and lab 4 (parts 2 and 3). It is the same agent as in [lab 2](../lab-2/README.md), which gets a memory, and then sandboxes that sleep until there is work.

Open [memory.html](memory.html) in a browser to see what the memory adds.

## Before you start

Start the platform with `make tools` and `make all` in `../platform`, and put your keys in `../lab-2/.env` as [lab 2 describes](../lab-2/README.md#run). If the platform of lab 2 is running already, only add the new parts there:

```bash
make axtools xray ax
```

The commands below run in `lab-4`.

## 1. The agent as a pod, with its memory in x-ray

```bash
make deploy
```

![Facts and the service map are saved in x-ray and given to later investigations; the reflection loop turns them into patterns; causes are not saved](../docs/images/memory.svg)

- **Access:** in x-ray's multi-tenant mode, each agent has its own memory and token. `make xray` in the platform sets this up with two MCP calls, `tenant_create` and `agent_create` ([xray-agent.sh](../platform/xray-agent.sh)).
- **Connection:** `make deploy` deploys the agent as in lab 2, and sets the two parameters `XRAY_MCP_URL` and `XRAY_TOKEN` ([agent-xray.yaml](agent-xray.yaml)).
- **What is saved:** facts about each issue, never what a model concluded, as that can be wrong ([ADR 20](../docs/adr/0020-memory-in-x-ray.md)). Later investigations start with these facts.
- **Where to see it:** http://triage.localhost/#issues, under "earlier issues".

### The service map

The agent has a live map, and saves in x-ray what it learns from it over time: which service was ever seen to call which, and since when. To see it for one service:

```bash
make recall QUERY="kind-lab shop/checkout"
```

The agent cannot draw a map in x-ray. This saves a picture of the live one:

```bash
make -C ../platform map
```

This needs a few minutes of traffic since the shop started. The map is at http://xray.localhost/ui; sign in with the [token of the agent](../platform/README.md#what-is-in-it).

### A real problem

The demo shop has [flags that break it](https://opentelemetry.io/docs/demo/feature-flags/). This one makes the email service use more and more memory, until Kubernetes kills it:

```bash
make -C ../platform flag FLAG=emailMemoryLeak VALUE=10000x
```

After a few minutes the issue is at http://triage.localhost, and `make recall` shows what the agent saved. Turn the flag off, and a few minutes later the entry also says when the pod was gone or healthy again:

```bash
make -C ../platform flag FLAG=emailMemoryLeak VALUE=off
```

If it happens again, the agent is told about the earlier time.

`failedReadinessProbe` (`on`) takes `cart` out of service, so that others fail with it. The chart has no readiness probe for `cart`; `make shop` in the platform adds one.

The agent only notices flags that make Kubernetes warn ([ADR 2](../docs/adr/0002-event-trigger.md)). Flags such as `paymentFailure` only make requests fail. All flags are at http://shop.localhost/feature, and `make -C ../platform load USERS=20` sends more traffic, so that they show sooner.

### Remember, analyze, forget

Tell the agent something it cannot know:

```bash
make remember TEXT="The Pod broken in the namespace default is a test of a bad image name, not an outage."
```

Ask at http://triage.localhost/#chat, for a question that needs x-ray, Kubernetes and GitHub:

> What does your memory say about the pod broken in the namespace default? Does that pod exist now? What is the latest release of the GitHub repo agent-substrate/substrate?

The answer says that the pod was a test, and the chat shows a call to each of the three servers. To take the note back, find its `qn` and forget it:

```bash
make recall QUERY="test of a bad image"
```

```bash
make forget QN="<the qn>"
```

The agent also organizes its memory by itself. Its reflection loop looks for patterns in past issues, such as a service that fails again and again, and later investigations start with them. After 12 hours, the facts about an issue become part of a pattern or are dropped, and only a line stays. The patterns are at http://triage.localhost/#issues.

## 2. A sample sandbox in AX

```bash
export PATH=$HOME/.ax/bin:$PATH
```

```bash
ax apply -f sample.yaml
```

A new task is suspended. Start it and look inside:

```bash
ax resume task sample
```

```bash
ax ssh sample -- sh -c 'uname -a; cat /workspace/hello.txt'
```

`uname` shows the kernel of gVisor, not that of the node. `ax suspend task sample` stops the task and frees its worker; files in `/workspace` are still there after the next `ax resume task sample`, which starts the command again.

AX Studio shows the same in a web page, at http://127.0.0.1:8088:

```bash
make -C ../platform studio
```

Tasks are not Kubernetes objects: `kubectl` does not list them, `ax get tasks` does. They run inside the pods in the namespace `ate-workers`.

## 3. The reasoner as AX tasks that sleep

The watcher stays a pod. The reasoner, the part of the agent that investigates, reflects and answers the chat, becomes two tasks of AX that are only awake while there is work for them:

![The watcher wakes the investigator or the reflector, each in its sandbox, which reach models, tools and x-ray only through an AX gateway](../docs/images/sandbox.svg)

**AX** runs the tasks, and is what our agent talks to. **Agent Substrate** is the layer below, which starts, suspends and resumes the sandboxes.

- The **watcher** cannot sleep, because a suspended process sees no events. It also has the decision model and the memory.
- The **investigator** looks for causes and answers the chat. It reaches Kubernetes, GitHub, traces and x-ray.
- The **reflector** reviews and organizes the memory. It reaches only x-ray and its model.

[ADR 11](../docs/adr/0011-lab-4-in-cluster-and-ax.md) says why it is split like this.

To split the agent:

```bash
make watcher
```

This creates the tasks ([task.yaml](task.yaml)) and sets the mode of the pod ([watcher.yaml](watcher.yaml)). To see it work, break something and watch the tasks:

```bash
kubectl --context kind-lab -n shop set image deployment/checkout checkout=ghcr.io/open-telemetry/demo:9.9.9-checkout
```

```bash
ax get tasks
```

The `investigator` changes to `Running` within a few seconds, the finding appears on http://triage.localhost, and after a minute without work (`--ax-idle`) the task is `Suspended` again. Undo the change:

```bash
kubectl --context kind-lab -n shop rollout undo deployment/checkout
```

How it works:

![A change of an issue goes to the investigation queue, whose rule lets high severity and requests through; the job then waits until the task is awake and fetches it](../docs/images/queues.svg)

- **Two queues.** The investigation queue keeps what is of high severity or was asked for, and tries again if it fails. The jobs queue wakes the task, which then fetches the job. Investigations, reflections and the chat have a jobs queue each, so none waits for the others.
- **No real keys in the sandbox.** Each task has its own gateway in [task.yaml](task.yaml), which lists all that it can reach and adds the API keys to its requests.
- **Own models.** They are set in [task.yaml](task.yaml). The reflector has a stronger one with only 20 free calls a day, so [watcher.yaml](watcher.yaml) lets it run every 3 hours. After a change, run `make watcher` again.
- **New tasks for each version.** AX cannot change a task and never deletes one, so `make watcher` creates new ones and deletes the old ones.

To do everything in one pod again:

```bash
make full
```

## Common failures

| What you see | Cause |
|---|---|
| `x509: certificate has expired` in the investigations of the task | The Mac slept. The timer that renews the certificates of the AX gateway stood still meanwhile. Run `kubectl --context kind-lab -n ate-system rollout restart deployment/atenet-egress` |
| Saving to x-ray times out | The embedder of x-ray's chart is built for Intel and takes 20 seconds per note on Apple Silicon. `make xray` builds one for it |
| `no admin token in the log of x-ray` | x-ray shows the token of its admin only in the log of its first start. Delete the MemoryCell of kind `x-ray-agent` with the title `admin`, restart x-ray, and run `make xray` again |
| 401 from x-ray | The Secret `xray` in the namespace `triage` holds an old token. `make deploy` copies the current one |
