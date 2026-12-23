# 6. Two-stage model pipeline and reflection loop

- Status: Accepted
- Date: 2026-12-22

## Context

Most Warnings do not deserve an investigation. Running a reasoning model with tools on each one is slow and expensive.

## Decision

1. A **decision model** classifies whether an event record is worth attention.
2. A **reasoning model** investigates a record with the Kubernetes and GitHub MCP tools and writes a finding onto the issue. Records of **high severity** are investigated at once.
3. Everything else waits for the **reflection loop**, described below, which picks what to investigate.

The first stage must always run, the other two only now and then. So they can also run apart, in a sandbox that sleeps ([ADR 11](0011-lab-4-in-cluster-and-ax.md)).

The decision model gets narrow questions, all in one request per record: is the problem **ongoing**, is the resource **broken**, was there serious **harm**, and is it **critical**: does it reach users or other services. For the last one it gets the place of the service on the [service map](0014-service-map.md): what it calls, what calls it, what depends on it, and how many of those calls fail now. Code combines them: a record is worth attention if it is ongoing and broken, or if there was harm. In a small test with 12 labelled cases this got 12 right, while one broad "does it need attention?" got 7 of 12 on a similar set.

Only Warning events enter the pipeline ([ADR 2](0002-event-trigger.md)).

Copies of the same pod share a finding, so 40 failing replicas cost one investigation and not 40. The agent investigates the copy with the most warning reasons, and of several the one that warned last. Kubernetes reports most problems on pods, but the reasoning model is told to look at what made the pod, such as its Deployment: that is where the cause and the fix usually are, and it still exists when the pod was replaced. The finding is reused for an hour, for copies that have no other reasons, and names the pod that was investigated.

The model ends an investigation with `submit_finding`, which has three fields: the root cause, the evidence and a suggested fix. An empty root cause means that none was found, so code does not have to look for words in a text. If the model answers in plain text instead, or reaches a limit, its text is kept and counts as no cause found. Chat answers are plain text, because only people read them.

### Severity

Fixed rules and the answer of the decision model set the severity:

- **High**: needs attention, is ongoing, and is a node, in a critical namespace (`--critical-namespaces`, default `kube-system`), one of at least 5 failing pods in its namespace (`--blast-radius`), or critical according to the decision model.
- **Medium**: needs attention, but none of that, such as a single failing pod or one kill for lack of memory.
- **Low**: does not need attention, as far as the events show.

One more failing pod can raise the severity of the others in the namespace. The model cannot lower what the fixed rules make high, and is not told what they say, so that its opinion is independent. It must be at least 75% sure that a problem is critical: in tests with 8 services, essential ones got 84% or more, and others at most 69%. The question asks what the service does, because failure rates alone also blamed services that broke at the same time as an essential one.

If the decision model fails four times in a row, which takes about 7 seconds, the problem counts as ongoing and worth attention until the model answers. So the fixed rules and the reflection loop work without it, and nodes and critical namespaces are still investigated at once. An earlier verdict stays.

The questions, the rules and how they combine are all in the package `decision`, so that they can change without touching the rest.

### Reflection loop

Reflection and investigation are separate jobs. An investigation looks for the cause of one problem, with tools. The reflection loop reviews and organizes what the agent knows. It does not look for causes and cannot reach the cluster, but it can ask for an investigation. Both can run at the same time, and each can have its own model (`--investigation-model` and `--reflection-model`): finding patterns in many issues is a different task than using tools to find one cause.

It follows the course's [build guide](https://github.com/triageagent-dev/alwayson/blob/main/skills/build-always-on-agent/SKILL.md). In each pass the reasoning model gets the past issues and patterns from the memory ([ADR 20](0020-memory-in-x-ray.md)), and all open issues and dismissed records together, each with its place on the service map. Its tools organize the memory:

- `save_pattern`: what at least two past issues have in common, and which ones, with a short title;
- `remove_pattern`: a pattern that no longer holds;
- `drop_facts`: the facts of past issues that are not worth keeping. That is refused for 12 hours after the last warning (`--reflection-protect-facts`). Afterwards the loop must decide: a pattern, or drop;
- two that search x-ray.

Our code checks each call at once and tells the model what is wrong with it. The changes are saved together at the end of the pass, so a pass that fails changes nothing. It must finish with `submit_reflection`, which contains:

- what matters most now: a headline of one sentence, the resources it is about, and what to do first. A paragraph was too hard to read;
- an opinion on every record that was not investigated, including dismissed ones: a reason, and whether to investigate it, at most 5 per pass (`--reflection-max-investigations`).

Code checks the submission. If the headline is empty, or opinions or decisions about facts are missing, it goes back to the model once. If a severe issue is missing from the resources, code adds it. Code does not judge the text beyond that: which issues are open and how severe they are comes from the rules, not from the headline.

When nothing is open or waiting any more, the headline is dropped, and the patterns stay.

A pass runs a minute after the start, then every 30 minutes while there are open issues, warnings that were not investigated, new past issues, or old facts to decide about (`--reflection-interval`). A new issue of high severity does not wait for that, only until the warnings have settled for 45 seconds. A request for each event instead would cost hundreds a day for a single failing pod.

Different from the guide: the prompt is not in x-ray; there are no messages, risks, temporary rules or issue actions.

The reasoning model has two limits, applied to each investigation, reflection and chat question:

- `--reasoning-max-tool-calls`: MCP tool calls;
- `--reasoning-max-model-calls`: requests to the model.

Searches of saved results ([ADR 19](0019-large-tool-results.md)) do not count towards either.

## Consequences

- Cheap calls filter the noise, and expensive ones are spent on real problems.
- A wrong "not worth attention" verdict hides a problem only until the next pass of the reflection loop.
- Repeats update an existing record. It is classified again only when it gets a new reason or its count has doubled since the last verdict, so a noisy resource costs few calls. A record is investigated again only when it gets a new reason, and then under the same rules.
- Copies are recognised by the pod name without its generated ending, because an Event does not name the owner. Runs of a CronJob count as copies too: the time of the run is left out of the names of its Jobs and pods. A changed CronJob keeps its name, so it can get the finding from before the change for up to an hour. A pod whose own name ends that way can be grouped wrongly, and two copies can fail for different reasons with the same warning. The chat can look at any single copy.
- The limits bound the cost of one investigation, but low ones can end it before the cause is found. The issue then says that a limit was reached, and keeps what was found.
- Event text and tool output are untrusted input to the models; read-only tools ([ADR 8](0008-read-only-mcp-tools.md)) limit the damage.
- A problem of medium severity, such as one pod that cannot start, can wait up to 30 minutes for its investigation, or longer while more are waiting than one pass can start.
- The decision model sees the failing calls of the moment of the warning, which lag by a minute or two. So a critical problem stays critical until it stops: a later answer cannot lower it. What spreads later is noticed when the model is asked again, or by the reflection loop.
- Many different workloads that fail in one namespace are each investigated at once, which costs about 3 requests each.
- The headline can be as old as the last pass. It is marked as outdated when something changed since.
- One pass covers at most 100 resources, the most severe first.
- Lab 5 workflows can reuse both stages.
