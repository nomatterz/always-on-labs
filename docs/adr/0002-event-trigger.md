# 2. Trigger on Kubernetes Warning events with informers

- Status: Accepted
- Date: 2026-12-22

## Context

The agent must react to cluster problems continuously, without polling or being asked. Kubernetes already reports problems as Events, but they are noisy and repeat often.

## Decision

A controller uses client-go informers on `events.k8s.io/v1` Events. An informer keeps one connection open and gets each event at once, and reconnects by itself.

- Normal events are skipped, Warnings are kept.
- Repeats for the same resource are not dropped: they are counted on one record, which also keeps the last-seen time.
- A record is dropped about an hour after its last warning, because Kubernetes keeps events that long by default. `--history` changes this.
- Warnings say when a problem starts, but nothing says when it is over. So once a minute, the agent looks up the resources of flagged issues that are not over yet, of any kind and by the same two questions: does it still exist, and what do its status conditions say? Gone, or healthy and without warnings for 2 minutes, means resolved. Broken means open. This costs no model calls, and no lookups while there are no such issues.
- In lab 2, records and issues are stored in memory, because a database would be thrown away soon: in lab 4, facts about issues are saved in x-ray, a Kubernetes-native agent memory ([ADR 20](0020-memory-in-x-ray.md)).

## Consequences

- One failing resource gives one record with a count, not a flood of issues or model calls.
- Informers list existing events on start and may redeliver them. Counting must be idempotent and respect the event's own `series.count`.
- Kubernetes keeps events only for a short time (one hour by default), so with a longer `--history` the record, not the Event, is our history.
- Not every resource reports its health: a Service or a StatefulSet has no conditions, and a failed Job stays failed. Their issues "went quiet" after about 15 minutes without warnings, which does not prove a fix.
- "Healthy" does not prove a fix either: a pod can be ready until it crashes again. The new warning then reopens the issue.
- Problems that emit no Warning event are not seen.
- A restart loses findings and counts; only events Kubernetes still keeps are read again.
- Storage stays in one package, so that lab 4 can add x-ray without touching the watcher or the pipeline.
