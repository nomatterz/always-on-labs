# 20. Keep facts in x-ray, and turn old ones into patterns

- Status: Accepted
- Date: 2026-12-23

## Context

The agent kept everything in memory, so it forgot each problem an hour after it was over, and could not see that one comes back every night. The labs ask for access to [x-ray](https://github.com/triageagent-dev/x-ray), a memory for agents that stores its entries as Kubernetes objects.

Memory should save model calls and give the model the right context. But what a model concludes can be wrong. If we saved it, one wrong cause would mislead later investigations.

## Decision

Our code saves facts, and the reflection loop turns them into patterns. Causes and suggested fixes are never saved.

| Entry | What is in it | Written by | Kept |
|---|---|---|---|
| Issue | What Kubernetes warned about, what is wrong with the object, what its Deployment runs and ran before, which calls failed, and how it was over | Code | At least 12 hours after the last warning, then the reflection loop decides |
| List of problems, one per cluster | A line for each issue: when, why, and how it was over | Code | Always; for low severity, 12 hours |
| Pattern | What at least two issues have in common, and which ones | The reflection loop; code checks that the issues exist | Until the loop removes it |
| Service over time | Every service it was ever seen to call or be called by, since when, and its problems so far | Code | Always |
| Note | What a person says with `make remember` | A person | Until `make forget` |

- **Facts are protected** for 12 hours (`--reflection-protect-facts`). After that, the reflection loop must make them part of a pattern or drop them. Code deletes them in both cases.
- **An investigation starts with what fits:** the facts about its workload, the patterns with it, up to five earlier issues, and the latest issue of each service that it calls. The model needs no calls to fetch these. It can also search, but gets no tool that writes ([ADR 8](0008-read-only-mcp-tools.md)).
- **The live map says what is true now** ([ADR 14](0014-service-map.md)), x-ray what we learned over time.
- **Each agent has its own memory,** called a tenant, and a token that opens no other one. The agent refuses a `--xray-mcp-url` that is not the endpoint of a tenant, such as the one for admins.
- **x-ray is optional.** While it is down, the agent works without it.

## Alternatives

- **Save findings too:** saves model calls after a restart, but keeps wrong conclusions.
- **Let the model delete:** in our first test it wanted to drop the facts of all 20 issues at once. Only the protection in code kept them.
- **x-ray's other memory server:** gives each entry a type, such as fact or hypothesis. But all agents share one token, and its page needs a GitHub, Microsoft or Google sign-in, or none at all.
- **Search for entries:** x-ray returns at most 20 per search. So our code reads the list of problems once, at its start, and the list says which other entries to read.

## Consequences

- After a restart, open problems of high severity are investigated again, but with Temporal, findings of the last hour are used ([ADR 12](0012-lab-5-temporal-workflows.md)). An issue that overlaps a saved one continues it, as Kubernetes only has the events of the last hour.
- After a rollout, the old and the new version of a pod can have warnings at the same time. They are one entry, as they are the same workload.
- The workload is guessed from the name of the pod.
- Dropped facts are gone for good. A light model once dropped those of 20 old problems in one pass, and we are not sure yet how to limit that ([open items](../../OPEN_ITEMS.md#3-what-should-the-memory-keep)). A pattern that a weak model worded badly is all that is left of them, besides the line on the list.
- A wrong "low" from the decision model loses the facts about that issue.
- To look up objects, the agent can read all that the role `view` allows, which excludes Secrets, and nodes. It never saves environment variables, which can contain secrets.
- Messages from Kubernetes can contain text from outside. The model is told that they are data.
- The time of a change comes from the ReplicaSets that Kubernetes keeps, so changes of StatefulSets and DaemonSets are not shown.
- An agent can only write text to x-ray, not maps. So `make map` in the platform saves the picture of the map, and it is as old as the last run.
- The list is rewritten with every change. 1000 issues are about 100 KB, which takes half a second. With many more, it needs one list per month.
- Tokens last 90 days, which is enough for the labs.
- The embedder of x-ray's chart is only built for Intel, and too slow on Apple Silicon. `make xray` builds one for it.
