# Lab 4: the agent with a memory, in the cluster and in a sandbox

This folder covers two labs: the one on x-ray's memory, and lab 4. It is the same agent as in [lab 2](../lab-2/README.md), on a [platform](../platform/README.md) with x-ray, Agent Substrate and AX. It has two steps: the agent gets a memory (part 1), and its reasoner moves into sandboxes that sleep until there is work (part 3). For a picture of what the memory adds to the pipeline, open [memory.html](memory.html) in a browser.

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

x-ray runs in its multi-tenant mode: each agent has its own memory and its own token. `make xray` in the platform makes the two MCP calls that this takes, `tenant_create` and `agent_create` ([xray-agent.sh](../platform/xray-agent.sh)).

`make deploy` deploys the agent as in lab 2, copies its token to its namespace, and sets the two parameters for the remote memory, `XRAY_MCP_URL` and `XRAY_TOKEN` ([agent-xray.yaml](agent-xray.yaml)). It then saves the facts about each issue in x-ray: what Kubernetes warned about, when, what is wrong with the affected object, what its Deployment runs and ran before, and which calls failed. Each investigation starts with these facts, and with recent issues of the services that the affected one calls. It does not save what a model concluded, as that can be wrong ([ADR 20](../docs/adr/0020-memory-in-x-ray.md)). http://triage.localhost/#issues shows the saved issues by resource, under "earlier issues".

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

The model can only search the memory; only code writes to it.

The agent also organizes its memory by itself. Its reflection loop looks for patterns in past issues, such as a service that fails again and again, and later investigations start with them. The facts about an issue are protected for 12 hours (`--reflection-protect-facts`). After that the loop decides whether they become part of a pattern or are dropped. A line about each issue stays ([ADR 20](../docs/adr/0020-memory-in-x-ray.md)). The patterns are at http://triage.localhost/#issues.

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

Why it is split like this ([ADR 11](../docs/adr/0011-lab-4-in-cluster-and-ax.md)):

- **The watcher cannot sleep,** because a suspended process sees no events. The whole agent as a task would never sleep either, and gain nothing from AX.
- **Reasoning is rare,** but needs the most: a reasoning model, many tools, and text from logs that nobody checked. It fits a sandbox that sleeps, reaches only the listed hosts and never has the real keys. That is why all of it is there: investigations, reflections and the chat.
- **There are two tasks,** because they need different things. The *investigator* also answers the chat, and reaches Kubernetes, GitHub and traces. The *reflector* reviews and organizes the memory, and reaches only x-ray and its model.
- **The decision model stays in the watcher,** because it decides whether the reasoner is worth waking.
- **The memory is in the watcher too.** It saves the facts and sends those that fit along with each job. The reasoner can only search for more.
- **The reasoner asks for its work,** because Substrate lets only AX call into a sandbox.

It is one image, and `--mode` says what it does:

| Mode | What it does |
|---|---|
| `full` (default) | Everything in one pod, as in part 1 |
| `watcher` | Leaves investigations, reflections and the chat to the reasoners in `--ax-investigation-task` and `--ax-reflection-task`. It has no voice |
| `reasoner` | Only does the `--jobs` of the watcher at `--watcher-url`: `investigation`, `reflection`, `chat` |

You choose between `full` and `watcher`. `reasoner` is only for the AX tasks: in another mode, it would watch the cluster a second time and save everything twice.

To split the agent:

```bash
make watcher
```

This pushes the image to a registry next to the cluster, as AX only runs images from one, creates the tasks ([task.yaml](task.yaml)) and sets the mode of the pod ([watcher.yaml](watcher.yaml)). To see it work, break something and watch the tasks:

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

- The watcher and the reasoner have the same secret in `JOBS_TOKEN`.
- Investigations, reflections and the chat have a queue each, so none waits for the others. While the reasoner writes, it sends the text so far to the watcher, which shows it on the page. It asks the watcher for the current issues and the service map over MCP.
- Each task has its own gateway in [task.yaml](task.yaml). It lists all that the sandbox can reach, and adds the API keys to its requests. The task itself only has placeholders.
- Each task has its own model in [task.yaml](task.yaml). `--investigation-model` for the investigator, `--reflection-model` for the reflector. The reflector has a stronger one, as good patterns need it. It allows only 20 free calls a day, so [watcher.yaml](watcher.yaml) sets `REFLECTION_INTERVAL` to 90 minutes. To change either, edit the file and run `make watcher` again.
- AX cannot change a task, and never deletes one. So `make watcher` owns them: it creates tasks only if the image or [task.yaml](task.yaml) changed, and after the rollout deletes the older ones, which it knows by their label. The watcher itself only resumes and suspends its tasks.

To do everything in one pod again:

```bash
make full
```

## Open points

To improve:

- **Measure the benefit.** We saw single examples ([memory.html](memory.html)). Run the same failures several times with and without memory, and compare the causes found and the model calls.
- **Problems without a warning.** The agent only starts from Warning events, so it misses a service that runs but answers with errors. The live map already has the failure rates.
- **More facts for some objects.** The exit code of a failed Job is only in its pod, and changes of StatefulSets and DaemonSets are not shown.
- **Close issues after a restart.** The entry of a problem that ended while the agent was down can keep "until at least".
- **Draw the map from the memory.** The picture in x-ray is made by hand with `make map`, and shows only the last 24 hours.
- **Keep the gateway of AX working after sleep.** If the Mac slept, someone has to restart it by hand, see below.
- **Delete old images.** Each version of the agent stays in the local registry, with about 24 MB.

To think about:

- **One investigation at a time.** Several reasoners could work at once: a worker of AX takes as many sandboxes as fit into its CPU and memory. But an investigation takes seconds and about 3 model calls, so our limit of 10 calls a minute is reached first ([ADR 11](../docs/adr/0011-lab-4-in-cluster-and-ax.md)).
- **Voice only works in the mode `full`.** It belongs to the reasoner, as it uses the same tools. But it needs a WebSocket to Gemini, which the gateway of AX refuses if it has to add the key. Substrate 1.1.0 allows it, and AX 0.4.0 installs 1.0.0. So wait for the next AX ([ADR 18](../docs/adr/0018-voice.md)).
- **How good the patterns are.** Code checks which issues a pattern is based on, but not its wording. A better model finds more of them.
- **What to forget.** Facts are dropped after 12 hours, but the list keeps a line about each issue forever.
- **How far to look.** An investigation gets issues of the services that are called directly, from the last day. The cause can be further away or older, but more context costs more tokens.
- **What the decision model dismisses** is not saved, so a wrong "harmless" leaves no trace.

## Common failures

| What you see | Cause |
|---|---|
| `x509: certificate has expired` in the investigations of the task | The Mac slept. The timer that renews the certificates of the AX gateway stood still meanwhile. Run `kubectl --context kind-lab -n ate-system rollout restart deployment/atenet-egress` |
| Saving to x-ray times out | The embedder of x-ray's chart is built for Intel and takes 20 seconds per note on Apple Silicon. `make xray` builds one for it |
| `no admin token in the log of x-ray` | x-ray shows the token of its admin only in the log of its first start. Delete the MemoryCell of kind `x-ray-agent` with the title `admin`, restart x-ray, and run `make xray` again |
| 401 from x-ray | The Secret `xray` in the namespace `triage` holds an old token. `make deploy` copies the current one |
