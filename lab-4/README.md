# Lab 4: the agent with a memory, in the cluster and in a sandbox

This folder covers two labs: the one on x-ray's memory, and lab 4. It is the same agent as in [lab 2](../lab-2/README.md), on a [platform](../platform/README.md) with x-ray, Agent Substrate and AX. For a picture of what the memory adds to the pipeline, open [memory.html](memory.html) in a browser.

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

x-ray runs in its multi-tenant mode: each agent has its own memory and its own token. `make xray` in the platform makes the two MCP calls that this takes, `tenant_create` and `agent_create` ([xray-agent.sh](../platform/xray-agent.sh)).

`make deploy` deploys the agent as in lab 2, copies its token to its namespace, and sets the two parameters for the remote memory, `XRAY_MCP_URL` and `XRAY_TOKEN` ([agent-xray.yaml](agent-xray.yaml)). It then saves the facts about each issue in x-ray: what Kubernetes warned about, when, what is wrong with the affected object, what its Deployment runs and ran before, and which calls failed. Each investigation starts with these facts. It does not save what a model concluded, as that can be wrong ([ADR 20](../docs/adr/0020-memory-in-x-ray.md)).

### The service map

With the demo shop running, save which service calls which:

```bash
make -C ../platform map
```

This needs a few minutes of traffic since the shop started. The map is at http://xray.localhost/ui; sign in with the [token of the agent](../platform/README.md#what-is-in-it).

### A real problem

The demo shop has [flags that break it](https://opentelemetry.io/docs/demo/feature-flags/). This one makes the email service use more and more memory, until Kubernetes kills it:

```bash
make -C ../platform flag FLAG=emailMemoryLeak VALUE=10000x
```

After a few minutes the issue is at http://triage.localhost, and `make recall` shows what the agent saved. Turn the flag off, and the entry says when the warnings ended 15 minutes after the last one:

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

The model can only search the memory. The agent's own code saves issues, and only a person can forget an entry ([ADR 20](../docs/adr/0020-memory-in-x-ray.md)).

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

## 3. The agent as an AX task

Not done yet.

## Common failures

| What you see | Cause |
|---|---|
| Saving to x-ray times out | The embedder of x-ray's chart is built for Intel and takes 20 seconds per note on Apple Silicon. `make xray` builds one for it |
| `no admin token in the log of x-ray` | x-ray shows the token of its admin only in the log of its first start. Delete the MemoryCell of kind `x-ray-agent` with the title `admin`, restart x-ray, and run `make xray` again |
| 401 from x-ray | The Secret `xray` in the namespace `triage` holds an old token. `make deploy` copies the current one |
