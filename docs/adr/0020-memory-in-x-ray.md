# 20. Keep facts in x-ray, and turn old ones into patterns

- Status: Accepted
- Date: 2026-12-23

## Context

The agent kept everything in memory, so it forgot each problem an hour after it was over, and could not see that one comes back every night. The labs ask for access to [x-ray](https://github.com/triageagent-dev/x-ray), a memory for agents that stores its entries as Kubernetes objects.

Memory should save model calls and give the model the right context. But what a model concludes can be wrong. If we saved it, one wrong cause would mislead later investigations.

## Decision

Our code saves facts in x-ray, and the reflection loop turns them into patterns. Causes are never saved:

- **Issues:** when Kubernetes warned about a resource, its messages, what the status of the affected object says is wrong, why containers stopped, what the Deployment runs and ran before, which calls to and from the service failed meanwhile, and how and when it was over. Our code writes this, not a model. Root causes and suggested fixes are not saved.
- **A list of problems:** one entry per cluster with every resource that had issues, and for each issue its time, the warning reasons and how it was over.
- **Issues of low severity:** one line on that list, with "of low severity", and no facts, so they cost no lookups. Only the reflection loop reads them. Our code deletes the line after 12 hours, as there are many of them.
- **Patterns:** what at least two issues have in common, such as a service that fails after each new image, with the list of these issues. The reflection loop finds them ([ADR 6](0006-two-stage-model-pipeline.md)). Code checks that the issues exist, so everyone can look up what a pattern is based on. It cannot check the wording.
- **Services over time:** one entry per service with every service that it was ever seen to call or be called by, since when, and since when that is missing. It also counts the problems so far, by warning reason. The agent compares it with its live map ([ADR 14](0014-service-map.md)) every minute and saves only what changed. The live map says what is true now, x-ray what we learned over time.
- **A picture of the map:** `make map` in the platform saves it as a map that x-ray can draw and follow. The agent only reads it.
- **What a person says:** `make remember`. Only a person deletes it, with `make forget`.

Facts about an issue are protected for 12 hours after its last warning (`--reflection-protect-facts`). Patterns can be made at any time. After the 12 hours, the reflection loop must decide: the facts become part of a pattern, or are not worth keeping. In both cases code deletes them. A pattern from before does not count, as it was made without this decision. The issue stays on the list, so numbers and the chart stay right. If the loop does not decide, the facts stay until the next pass.

An investigation starts with the facts about its workload, why its containers stopped, the patterns with it, up to five earlier issues, and the latest issue of the last day of each service that it calls. The live map says where to look, the memory what happened there. The model needs no calls to fetch these. If the reasoner runs in a sandbox ([ADR 11](0011-lab-4-in-cluster-and-ax.md)), the watcher sends them along with the job, and stays the only one that saves. The model can also search with `recall` and `search_graph`. It gets no tool that writes ([ADR 8](0008-read-only-mcp-tools.md)).

Kubernetes forgets events after an hour, so after a restart the agent can see only the end of an issue. An issue that overlaps a saved one of the same resource continues it, and one that is over and has no new warnings is left as it is. A repeat after more than 15 minutes of silence on average is a new issue, as Kubernetes adds it to an event of hours ago.

x-ray returns at most 20 entries per search, or 100 previews. So our code does not search: it reads the list of problems once, at its start, and the list says which other entries to read. The page shows the list as "earlier issues", so people know what the agent knows, and its chart counts them. It reads the facts about an issue when someone opens it.

We run x-ray's tenant memory server, where each agent has its own memory, called a tenant, and a token that opens no other one. The agent refuses a `--xray-mcp-url` that is not the endpoint of a tenant, such as the one for admins. `make xray` creates both with two calls to x-ray's admin tools. x-ray is optional: `--xray-mcp-url`, with the token in `XRAY_TOKEN`. While it is down, the agent works without it.

## Alternatives

- **Save findings too:** saves model calls after a restart, but keeps wrong conclusions.
- **Let the model delete:** in our first test it wanted to drop the facts of all 20 issues at once. Only the protection in code kept them.
- **x-ray's other memory server:** gives each entry a type, such as fact or hypothesis. But all agents share one token, and its page needs a GitHub, Microsoft or Google sign-in, or none at all.
- **Relations as text entries:** x-ray draws and follows the links of a map, but not those in a text.

## Consequences

- After a restart, open problems are investigated again.
- The list of problems is rewritten with every change. 1000 issues are about 100 KB, which x-ray saves in half a second. With many more, it needs one list per month.
- The decision model still chooses what needs attention. Of the rest only the line is saved, so a wrong "low" loses the facts about it.
- Warning events stay the only trigger. When one needs attention, our code looks up the affected object, of any kind. After that it only looks at this object again until the issue is over ([ADR 2](0002-event-trigger.md)).
- The time of a change comes from the ReplicaSets that Kubernetes keeps. After a rollback the exact time is unknown. Changes of StatefulSets and DaemonSets are not shown.
- The agent has the same read-only access as the Kubernetes MCP server: the role `view`, which excludes Secrets, and nodes. It saves only the status, images, memory limits and whether there is a readiness probe, never environment variables, which can contain secrets.
- "Missing" means no calls in the 24 hours before. If VictoriaMetrics loses its data, relations can be missing for a while, but keep their first date.
- An agent can only write text to x-ray, not maps. So the picture is from the last `make map`. A call that has no traffic in the 24 hours before is missing.
- After a rollout, the old and the new version of a pod can have warnings at the same time. They are one entry, as they are the same workload.
- Earlier issues are matched by the name of the workload, which is guessed from the name of the pod.
- Messages from Kubernetes can contain text from outside. The model is told that they are data.
- Dropped facts are gone for good. A pattern that a weak model worded badly is all that is left of them, besides the line on the list.
- Entries have no type. Tokens last 90 days, which is enough for the labs.
- The embedder that x-ray's chart uses is only built for Intel. In emulation, saving an entry took 20 seconds and failed; `make xray` builds one for Apple Silicon, which takes 0.1 seconds.
