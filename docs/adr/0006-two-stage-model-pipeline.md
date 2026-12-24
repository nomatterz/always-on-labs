# 6. Two-stage model pipeline and reflection loop

- Status: Accepted
- Date: 2026-12-22

## Context

Most Warnings do not deserve an investigation. Running a reasoning agent with tools on each one is slow and expensive.

## Decision

Each part has one job:

| Part | Its job | Starts when |
|---|---|---|
| **Watcher** | Turns warnings into issues, and gives each a severity with a **decision model** and fixed rules | a warning arrives |
| **Investigator** | Looks for the cause of one issue. It is a **ReAct agent**: a reasoning model thinks, calls a read-only tool, looks at the result and goes on, until it submits a finding | an issue of **high severity** changes, or a person clicks "Investigate" |
| **Reflection loop** | Also a ReAct agent, with other tools. Reviews and organizes the memory, finds patterns, and says what matters most now | every 30 minutes, or 3 hours with sandboxes, to save free model calls. Earlier for a new issue of high severity |
| **Person** | Decides whether anything else needs an investigation | |

The parts do not call each other. The store reports each issue that changed (`Store.OnChange`), and the investigator decides whether to act and reads the rest from the store. So the store only keeps data, the rule for when to investigate is in one place, and an event that comes twice does no harm.

### Severity

The decision model gets four narrow questions in one request: is the problem **ongoing**, is the resource **broken**, was there serious **harm**, and is it **critical**, which means that it reaches users or other services. For the last one it gets the place of the service on the [service map](0014-service-map.md). An issue needs attention if it is ongoing and broken, or if there was harm. In a small test with 12 labelled cases this got 12 right, while one broad "does it need attention?" got 7 of 12 on a similar set.

- **High**, investigated at once: needs attention, is ongoing, and is a node, in a critical namespace (`--critical-namespaces`), one of at least 5 failing pods in its namespace (`--blast-radius`), or critical according to the decision model.
- **Medium**, investigated if a person asks: needs attention, but none of that.
- **Low**, investigated if a person asks: does not need attention. It stays on the page for an hour and in the memory for 12, so that the reflection loop can notice when it keeps coming back.

The model cannot reject a warning or lower what the fixed rules make high, and is not told what they say, so that its opinion is independent. It must be at least 75% sure that a problem is critical: in tests with 8 services, essential ones got 84% or more, and others at most 69%.

If the decision model fails four times in a row, the problem counts as ongoing and worth attention until it answers. So the fixed rules work without it.

### Investigation

- Copies of the same pod share a finding for an hour, so 40 failing replicas cost one investigation.
- Up to 3 problems are investigated at the same time (`--parallel-investigations`).
- Right before it starts, our code asks Kubernetes about the object. If it is gone or healthy again, no model is called, unless a person asked. Otherwise the agent would investigate long deleted pods after each restart, as Kubernetes keeps events for an hour.
- The model ends with `submit_finding`: root cause, evidence and a suggested fix. An empty root cause means that none was found, so code does not have to look for words in a text.
- `--reasoning-max-tool-calls` and `--reasoning-max-model-calls` limit each investigation, reflection and chat question.

### Reflection loop

It does not look for causes, cannot reach the cluster, and does not start investigations. It can have its own model, as finding patterns in many issues is a different task than using tools to find one cause. It follows the course's [build guide](https://github.com/triageagent-dev/alwayson/blob/main/skills/build-always-on-agent/SKILL.md), but the prompt is not in x-ray, and there are no messages, risks, temporary rules or issue actions.

In each pass the model gets the open issues, and the past issues and patterns from the memory ([ADR 20](0020-memory-in-x-ray.md)). It can save and remove patterns, drop old facts and search x-ray. Our code checks each change and saves all together at the end, so a pass that fails changes nothing.

It ends with `submit_reflection`: a headline of one sentence, the resources it is about, and what to do first. If a severe issue is missing there, code adds it.

A new issue of high severity starts a pass once the warnings have settled for 45 seconds. A request for each event instead would cost hundreds a day for a single failing pod.

## Alternatives

- **The reflection loop picks what to investigate:** we had this first. It mixed two jobs, and problems waited up to 3 hours.
- **The decision model compares each warning with the known patterns:** we tried it. Patterns in the same question changed its other answers: one pod went from 88% to 17% broken. A question of its own fixed that, but costs a second call per warning. An investigation gets the patterns about its resource anyway.
- **Investigate medium severity too, once it lasted 5 minutes:** most of the model calls would go to single pods. A person can start these with one click.
- **The watcher calls the investigator directly:** then the watcher has to know who needs what.

## Consequences

- Cheap calls filter the noise, and expensive ones are spent on real problems.
- An issue is rated again only when it gets a new reason or its count has doubled, and investigated again only when it gets a new reason.
- Only a person can correct a wrong "low", or have a medium problem investigated. If nobody has the page open, nobody notices, as the agent does not send messages yet ([open items](../../OPEN_ITEMS.md)).
- A critical problem stays critical until it stops, because the failing calls on the map lag by a minute or two.
- Copies are recognised by the pod name without its generated ending, because an Event does not name the owner. So pods can be grouped wrongly, and two copies can fail for different reasons with the same warning. The chat can look at any single copy.
- Low limits can end an investigation before the cause is found. The issue then says so, and keeps what was found.
- The headline can be as old as the last pass. It is marked as outdated when something changed since.
