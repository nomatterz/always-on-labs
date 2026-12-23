# Next steps

What we want to try, measure and decide after the labs. The labs come first: until they are handed in, nothing here has to be built.

After that, the agent becomes a project of its own, and will also watch other things than Kubernetes. This page collects what we learned for that. The [ADRs](adr/README.md) explain decisions that are made; this page has what is still open.

- [Ideas to keep](#ideas-to-keep)
- [Experiments](#experiments)
- [Questions to decide](#questions-to-decide)
- [Beyond Kubernetes](#beyond-kubernetes)
- [Known gaps](#known-gaps)

## Ideas to keep

These are why the agent is built as it is. They do not depend on Kubernetes.

| Idea | Why | Decided in |
|---|---|---|
| Something cheap runs always, something expensive only when needed | Most signals are harmless, and a reasoning model for each is slow and costly | [ADR 6](adr/0006-two-stage-model-pipeline.md) |
| React to events instead of asking all the time | It is faster, and costs nothing while all is well | [ADR 2](adr/0002-event-trigger.md) |
| Code sets the severity, models only answer narrow questions | Rules can be tested and explained. Narrow questions got more right than one broad one | [ADR 6](adr/0006-two-stage-model-pipeline.md) |
| Watcher, investigator and reflection loop each have one job | The watcher filters, the investigator finds the cause of one problem, the reflection loop sees what many have in common. They need different tools, models and timing, and react to events instead of calling each other | [ADR 6](adr/0006-two-stage-model-pipeline.md), [ADR 11](adr/0011-lab-4-in-cluster-and-ax.md) |
| The memory keeps facts and patterns, never causes | A wrong cause would mislead the next investigation. A pattern names its issues, so it can be checked | [ADR 20](adr/0020-memory-in-x-ray.md) |
| Models propose, code checks | A model once wanted to drop the facts of all 20 issues at once. Code refused | [ADR 20](adr/0020-memory-in-x-ray.md) |
| Relations are measured, never guessed | How bad a problem is depends on who needs the service | [ADR 14](adr/0014-service-map.md) |
| The model can only read, and never sees a key | It reads logs that anyone can write to | [ADR 8](adr/0008-read-only-mcp-tools.md), [ADR 11](adr/0011-lab-4-in-cluster-and-ax.md) |

## Experiments

So far we have single examples, not measurements. **The first step is a fixed set of failures** that a script can cause and undo, each with its known cause: a wrong image, too little memory, a dependency that is down, a failing readiness probe, and a few harmless ones. Without it, the results of the experiments below cannot be compared.

| Question | Why we ask | How to find out |
|---|---|---|
| Does the memory help? | It is the point of lab 4, but we only saw examples | Same failures with and without x-ray: right causes, model calls, tokens |
| Do patterns help, or do they mislead? | They come from a model, and an investigation reads them first | Same failures with facts only, with patterns only, and with both. Add a wrong pattern on purpose |
| Does the reflection loop organize the memory well? | Code checks what it may do, not whether a pattern is true or useful. The first nine were mostly concrete, but one mixed two problems and one repeated three others. The facts behind a poor pattern are deleted after 12 hours | A fixed set of past issues with known patterns: count what the loop finds, misses and invents, over several passes |
| Which model for reflection? | The light `gemini-3.5-flash-lite` wrote "fails repeatedly". `gemini-4-hydrogen` saw that three services failed right after a wrong image. That was one pass each | Same past issues, several models, several passes. A person rates the patterns |
| Which model for investigations? | They run more often, so the price matters more | Same failures: right causes for the money |
| How often to reflect? | Every 3 hours was chosen to fit into 20 free calls a day, not because it is best. One pass used 2 calls, 33,500 input and 6,800 output tokens, about $0.10 if paid | Compare 30 minutes, 3 hours and once a day: new patterns per pass, and how old the headline gets |
| Are 12 hours the right protection for facts? | It is a guess. Too short loses details, too long makes each pass more expensive | Look at dropped facts after a few weeks: did a later investigation miss them? |
| How often is the decision model wrong? | What it rates low is only shown for an hour and listed for 12, so a wrong "harmless" is easy to miss | Save a sample of what it rates low, and let a person check it |
| How much context is enough? | An investigation gets 5 earlier issues, and the last day of the services it calls. More costs more, and can distract | Vary both, and compare causes and tokens |

## Questions to decide

**Memory**

- When is a problem really over? Today the status of the affected object decides, which is enough for simple issues. A healthy pod does not prove that its users are fine: failing calls and other services matter too.
- When should a pattern expire? One that no new issue confirms may no longer be true. We would start with 30 days, as in the mentor's agent.
- Should a person be able to confirm, correct or delete a pattern on the page? That would also tell us how good they are.
- Should a pattern lead to action, such as a suggestion to fix the cause for good, instead of only helping the next investigation?
- Should a cause be saved once a person confirmed it, or once the fix worked? Then it is a fact.
- The list keeps one line for each issue forever. When does it need to be split or summed up?

**Reflection**

- It wakes by the clock. Should it wake after a number of new issues instead? That saves calls in quiet times.
- What should happen if its model is not available: a second model, or simple rules for the headline?

**Telling people**

- The agent only shows what it found, also a status that was asked for. How should it reach someone who does not have the page open: a chat message, a page to whoever is on call? Only for high severity, or also for a medium one that lasts or keeps coming back? Too many messages are ignored.

**Investigations**

- Medium severity waits for a person. If people click "Investigate" for most of them, the rules for high severity are too narrow.
- Several at the same time: AX can run several tasks, but our code hands out one at a time, and the limit of 10 model calls a minute allows about 3 investigations a minute. Raise that limit first.
- Should the agent ever fix something itself? Today it cannot. A first step could be to propose a pull request that a person merges.

**Running it for real**

- The web page has no login, and what the agent reads goes to the model provider.
- Findings and usage counts are lost with a restart. Which of them need a database?
- Who is told, and how? Today someone has to look at the page.

## Beyond Kubernetes

Possible sources: alerts from monitoring, logs, CI pipelines, cloud services, databases. What we have splits like this:

| Part | Today | To extend it |
|---|---|---|
| Pipeline, reflection, job queues, model limits, traces | Hardly know Kubernetes | Keep |
| Signals | Only Warning events of Kubernetes | A common form for a signal: what it is about, what happened, when, and whether it is over |
| Names of things | Cluster, namespace, kind and name, everywhere in the code | One general name for any thing, such as source, type and path. **This change touches the most code, so do it first** |
| Facts about a thing | Looked up in the Kubernetes API | One lookup for each source |
| Is it over? | Kubernetes says so | Each source needs its own answer. Some have none, and only go quiet |
| Severity | Rules on nodes, critical namespaces and failing pods | General rules, such as who depends on it, plus some for each source |
| Relations | Traffic between services in the cluster | Also things outside, such as a database or a cloud service |
| Tools and prompts | Kubernetes, GitHub, Tempo; the prompts explain pods and Deployments | A set of tools and a part of the prompt for each source |

How to start: add **one** second source that is very different, such as failed CI runs, and only then decide on interfaces. With one source, we would guess what they have in common.

Open: does one agent watch everything, or one for each source with a shared memory? With a shared memory, reflection could find patterns across sources, such as "this service fails after each deployment on a Friday".

## Known gaps

Smaller things that we know about. Limits in the code are marked with `shortcut:` and say when to change them:

```bash
grep -rn 'shortcut:' agent
```

- **Problems without a warning.** A service that runs but answers with errors is not noticed. The service map already has the failure rates.
- **More facts for some objects.** The exit code of a failed Job is only in its pod, and changes of StatefulSets and DaemonSets are not shown.
- **Issues that end while the agent is down** can keep "until at least" in the memory.
- **The picture of the map in x-ray** is made by hand with `make map`, and shows only the last 24 hours.
- **Failing calls from the agent to x-ray.** The service map shows about 20%. We have not looked for the reason.
- **The gateway of the sandbox after sleep.** If the Mac slept, its certificate can expire, and someone has to [restart it](../lab-4/README.md#common-failures).
- **Voice in the sandbox** waits for a release of AX with Substrate 1.1.0 ([ADR 18](adr/0018-voice.md)).
- **Old images of the agent** stay in the local registry, about 24 MB for each version.

**Built, but not tested for real:**

- [ ] A whole investigation, reflection and status in Temporal with a real model. In the cluster, they were started and went on after a restart, but the quota of the model was used up before a result.
- [ ] Asking for a status in the chat. The tool ran in tests only.
- [ ] The whole way from an empty cluster to the running page. So far only the single steps ran.
- [ ] `make -C platform stop`, then `start`.
- [ ] A spoken conversation, since the chat moved to the reasoner.
- [ ] Closing the page in the middle of an answer. The reasoner should stop; only an automated test covers it.
- [ ] Another model provider. That path only ran against a fake model.
- [ ] Several clusters at once, and a node or a disk that really fails.
