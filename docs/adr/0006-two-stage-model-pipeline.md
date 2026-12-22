# 6. Two-stage model pipeline and reflection loop

- Status: Proposed
- Date: 2026-12-22

## Context

Most Warnings do not deserve an investigation. Running a reasoning model with tools on each one is slow and expensive.

## Decision

1. A **decision model** classifies whether an event record is worth attention.
2. A **reasoning model** investigates a record with the Kubernetes and GitHub MCP tools and writes a finding onto the issue. Records of **high severity** are investigated at once.
3. Everything else waits for the **reflection loop**, described below, which picks what to investigate.

The decision model gets narrow questions, all in one request per record: is the problem **ongoing**, is the resource **broken**, was there serious **harm**, and is it **critical**: does it reach users or other services. For the last one it gets the place of the service on the [service map](0014-service-map.md): what it calls, what calls it, what depends on it, and how many of those calls fail now. Code combines them: a record is worth attention if it is ongoing and broken, or if there was harm. In a small test with 12 labelled cases this got 12 right, while one broad "does it need attention?" got 7 of 12 on a similar set.

Only Warning events enter the pipeline ([ADR 2](0002-event-trigger.md)).

Copies of the same pod share a finding, so 40 failing replicas cost one investigation and not 40. The agent investigates the copy with the most warning reasons. The finding is reused for an hour, for copies that have no other reasons, and names the pod that was investigated.

### Severity

Fixed rules and the answer of the decision model set the severity:

- **High**: needs attention, is ongoing, and is a node, in a critical namespace (`--critical-namespaces`, default `kube-system`), one of at least 5 failing pods in its namespace (`--blast-radius`), or critical according to the decision model.
- **Medium**: needs attention, but none of that, such as a single failing pod or one kill for lack of memory.
- **Low**: does not need attention, as far as the events show.

One more failing pod can raise the severity of the others in the namespace. The model cannot lower what the fixed rules make high, and is not told what they say, so that its opinion is independent. It must be at least 75% sure that a problem is critical: in tests with 8 services, essential ones got 84% or more, and others at most 69%. The question asks what the service does, because failure rates alone also blamed services that broke at the same time as an essential one.

If the decision model fails four times in a row, which takes about 7 seconds, the problem counts as ongoing and worth attention until the model answers. So the fixed rules and the reflection loop work without it, and nodes and critical namespaces are still investigated at once. An earlier verdict stays.

The questions, the rules and how they combine are all in the package `decision`, so that they can change without touching the rest.

### Reflection loop

It follows the course's [build guide](https://github.com/triageagent-dev/alwayson/blob/main/skills/build-always-on-agent/SKILL.md). In each pass the reasoning model gets all open issues and all dismissed records together, each with its place on the service map. It has the read-only tools and must finish with `submit_reflection`, which contains:

- a health summary, which must name the issues of high severity and not claim that all is well while there are any;
- an opinion on every record that was not investigated, including dismissed ones: a reason, and whether to investigate it, at most 5 per pass (`--reflection-max-investigations`);
- at most three notes to remember, and notes to forget. The next pass gets them.

Code checks the submission. If the summary is wrong or opinions are missing, it goes back to the model once. If a severe issue is still missing from the summary, code adds it.

A pass runs a minute after the start, then every 3 hours while there are warnings (`--reflection-interval`), and when something changed and settled for 45 seconds, but at least 30 minutes after the last pass (`--reflection-min-gap`). A new issue of high severity skips that gap. A request for each event instead would cost hundreds a day for a single failing pod.

Different from the guide: notes and the prompt are not in x-ray before lab 4, so notes are lost on restart; there are no messages, risks, temporary rules or issue actions.

The reasoning model has two limits, applied to each investigation, reflection and chat question:

- `--reasoning-max-tool-calls`: MCP tool calls;
- `--reasoning-max-model-calls`: requests to the model.

## Consequences

- Cheap calls filter the noise, and expensive ones are spent on real problems.
- A wrong "not worth attention" verdict hides a problem only until the next pass of the reflection loop.
- Repeats update an existing record. It is classified again only when it gets a new reason or its count has doubled since the last verdict, so a noisy resource costs few calls. A record is investigated again only when it gets a new reason, and then under the same rules.
- Copies are recognised by the pod name without its generated ending, because an Event does not name the owner. A pod whose own name ends that way can be grouped wrongly, and two copies can fail for different reasons with the same warning. The chat can look at any single copy.
- The limits bound the cost of one investigation, but low ones can end it before the cause is found. The issue then says that a limit was reached, and keeps what was found.
- Event text and tool output are untrusted input to the models; read-only tools ([ADR 8](0008-read-only-mcp-tools.md)) limit the damage.
- A problem of medium severity, such as one pod that cannot start, can wait up to 30 minutes for its investigation, or longer while more are waiting than one pass can start.
- The decision model sees the failing calls of the moment of the warning, which lag by a minute or two. So a critical problem stays critical until it stops: a later answer cannot lower it. What spreads later is noticed when the model is asked again, or by the reflection loop.
- Many different workloads that fail in one namespace are each investigated at once, which costs about 3 requests each.
- The summary can be as old as the last pass. It is marked as outdated when something changed since.
- One pass covers at most 100 resources, the most severe first.
- Lab 5 workflows can reuse both stages.
