# 6. Two-stage model pipeline and reflection loop

- Status: Accepted
- Date: 2026-12-22

## Context

Most Warnings do not deserve an investigation. Running a reasoning model with tools on each one is slow and expensive.

## Decision

Each part has one job:

| Part | Its job | Starts when |
|---|---|---|
| **Watcher** | Filters: turns warnings into issues, and gives each a severity with a **decision model** and fixed rules | a warning arrives |
| **Investigator** | Looks for the cause of one issue, with a **reasoning model** and read-only tools | an issue of **high severity** changes, or a person clicks "Investigate" |
| **Reflection loop** | Reviews and organizes the memory, finds patterns, and says what matters most now | every 30 minutes, and earlier for a new issue of high severity |
| **Person** | Decides whether anything else needs an investigation, and whether the system needs tuning | |

The parts do not call each other. The store tells the investigator that an issue is new or changed (`Store.OnChange`), and the investigator decides whether to act. So the store only keeps data, the rule for when to investigate is in one place, and nothing has to ask again and again whether there is work. The event only says which issue to look at. The investigator reads the rest from the store, so events that come twice do no harm.

The watcher must always run, the other two only now and then. So they can also run apart, in sandboxes that sleep ([ADR 11](0011-lab-4-in-cluster-and-ax.md)).

The decision model gets narrow questions, all in one request per record: is the problem **ongoing**, is the resource **broken**, was there serious **harm**, and is it **critical**: does it reach users or other services. For the last one it gets the place of the service on the [service map](0014-service-map.md): what it calls, what calls it, what depends on it, and how many of those calls fail now. Code combines them: a record is worth attention if it is ongoing and broken, or if there was harm. In a small test with 12 labelled cases this got 12 right, while one broad "does it need attention?" got 7 of 12 on a similar set.

Only Warning events enter the pipeline ([ADR 2](0002-event-trigger.md)).

Copies of the same pod share a finding, so 40 failing replicas cost one investigation and not 40. The agent investigates the copy with the most warning reasons, and of several the one that warned last. Kubernetes reports most problems on pods, but the reasoning model is told to look at what made the pod, such as its Deployment: that is where the cause and the fix usually are, and it still exists when the pod was replaced. The finding is reused for an hour, for copies that have no other reasons, and names the pod that was investigated.

The model ends an investigation with `submit_finding`, which has three fields: the root cause, the evidence and a suggested fix. An empty root cause means that none was found, so code does not have to look for words in a text. If the model answers in plain text instead, or reaches a limit, its text is kept and counts as no cause found. Chat answers are plain text, because only people read them.

### Severity

Fixed rules and the answer of the decision model set the severity:

- **High**, investigated at once: needs attention, is ongoing, and is a node, in a critical namespace (`--critical-namespaces`, default `kube-system`), one of at least 5 failing pods in its namespace (`--blast-radius`), or critical according to the decision model.
- **Medium**, investigated if a person asks: needs attention, but none of that, such as a single failing pod or one kill for lack of memory.
- **Low**, investigated if a person asks: does not need attention, as far as the events show. The model cannot reject a warning, only rate it low. It stays on the page for an hour, and on the list in the memory for 12 hours ([ADR 20](0020-memory-in-x-ray.md)), so that the reflection loop can notice when it keeps coming back.

One more failing pod can raise the severity of the others in the namespace. The model cannot lower what the fixed rules make high, and is not told what they say, so that its opinion is independent. It must be at least 75% sure that a problem is critical: in tests with 8 services, essential ones got 84% or more, and others at most 69%. The question asks what the service does, because failure rates alone also blamed services that broke at the same time as an essential one.

If the decision model fails four times in a row, which takes about 7 seconds, the problem counts as ongoing and worth attention until the model answers. So the fixed rules work without it, and nodes and critical namespaces are still investigated at once. An earlier verdict stays.

The questions, the rules and how they combine are all in the package `decision`. When to ask, rate and investigate is in the package `pipeline`, with one file for each part. So each can change without touching the rest.

### Reflection loop

Reflection and investigation are separate jobs. An investigation looks for the cause of one problem, with tools. The reflection loop reviews and organizes what the agent knows. It does not look for causes, cannot reach the cluster, and does not start investigations. Both can run at the same time, and each can have its own model (`--investigation-model` and `--reflection-model`): finding patterns in many issues is a different task than using tools to find one cause.

It follows the course's [build guide](https://github.com/triageagent-dev/alwayson/blob/main/skills/build-always-on-agent/SKILL.md). In each pass the reasoning model gets the past issues and patterns from the memory ([ADR 20](0020-memory-in-x-ray.md)), and all open issues together, each with its place on the service map. Its tools organize the memory:

- `save_pattern`: what at least two past issues have in common, and which ones, with a short title;
- `remove_pattern`: a pattern that no longer holds, or that another one covers;
- `drop_facts`: the facts of past issues that are not worth keeping. That is refused for 12 hours after the last warning (`--reflection-protect-facts`). Afterwards the loop must decide: a pattern, or drop;
- two that search x-ray.

Our code checks each call at once and tells the model what is wrong with it. The changes are saved together at the end of the pass, so a pass that fails changes nothing. It must finish with `submit_reflection`, which says what matters most now: a headline of one sentence, the resources it is about, and what to do first. A paragraph was too hard to read.

Code checks the submission. If the headline is empty, or decisions about facts are missing, it goes back to the model once. If a severe issue is missing from the resources, code adds it. Code does not judge the text beyond that: which issues are open and how severe they are comes from the rules, not from the headline.

When nothing is open any more, the headline is dropped, and the patterns stay.

A pass runs a minute after the start, then every 30 minutes while there are open issues, new past issues, or old facts to decide about (`--reflection-interval`). A new issue of high severity does not wait for that, only until the warnings have settled for 45 seconds. A request for each event instead would cost hundreds a day for a single failing pod.

Different from the guide: the prompt is not in x-ray; there are no messages, risks, temporary rules or issue actions.

The reasoning model has two limits, applied to each investigation, reflection and chat question:

- `--reasoning-max-tool-calls`: MCP tool calls;
- `--reasoning-max-model-calls`: requests to the model.

Searches of saved results ([ADR 19](0019-large-tool-results.md)) do not count towards either.

## Alternatives

- **The reflection loop picks what to investigate:** we had this first. It mixed two jobs, problems waited up to 3 hours, and it gave an opinion on every warning that a rule had already rated.
- **The decision model compares each warning with the known patterns:** we tried it. Patterns in the same question changed its other answers: one pod went from 88% to 17% broken, because a pattern said that it had become healthy again. A question of its own fixed that, but costs a second call per warning. It is not needed: an investigation gets the patterns about its resource anyway, and a known pattern is no reason to investigate.
- **Investigate medium severity too, once it lasted 5 minutes:** one more rule, and most of the model calls would go to single pods. A person can start these with one click.
- **The watcher calls the investigator directly:** then the watcher has to know who needs what, and each new listener changes it.

## Consequences

- Cheap calls filter the noise, and expensive ones are spent on real problems.
- A wrong "low" is not corrected by the agent. The issue is on the page with the reason, and if it keeps coming back, the reflection loop can find a pattern. Until then only a person can notice.
- Repeats update an existing record. It is classified again only when it gets a new reason or its count has doubled since the last verdict, so a noisy resource costs few calls. A record is investigated again only when it gets a new reason, and then under the same rule.
- Right before an investigation, our code asks Kubernetes about the object. If it is gone or healthy again, no model is called. Kubernetes keeps events for an hour, so after a restart the agent would otherwise investigate pods that were deleted long ago. If a person asks, it investigates anyway.
- Copies are recognised by the pod name without its generated ending, because an Event does not name the owner. Runs of a CronJob count as copies too: the time of the run is left out of the names of its Jobs and pods. A changed CronJob keeps its name, so it can get the finding from before the change for up to an hour. A pod whose own name ends that way can be grouped wrongly, and two copies can fail for different reasons with the same warning. The chat can look at any single copy.
- The limits bound the cost of one investigation, but low ones can end it before the cause is found. The issue then says that a limit was reached, and keeps what was found.
- Event text and tool output are untrusted input to the models; read-only tools ([ADR 8](0008-read-only-mcp-tools.md)) limit the damage.
- A problem of medium severity, such as one pod that cannot start, has no known cause until someone asks. If nobody has the page open, nobody notices: the agent does not send messages yet ([next steps](../next-steps.md)).
- The decision model sees the failing calls of the moment of the warning, which lag by a minute or two. So a critical problem stays critical until it stops: a later answer cannot lower it. What spreads later is noticed when the model is asked again.
- Many different workloads that fail in one namespace are each investigated at once, which costs about 3 requests each.
- The headline can be as old as the last pass. It is marked as outdated when something changed since.
- One pass covers at most 100 resources, the most severe first.
- Lab 5 workflows can reuse both stages.
