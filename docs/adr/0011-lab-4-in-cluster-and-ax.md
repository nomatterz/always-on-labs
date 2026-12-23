# 11. Lab 4: run the same agent in the cluster and on AX

- Status: Proposed
- Date: 2026-12-22

## Context

Lab 4 uses [AX](https://github.com/google/ax), which runs agents as Tasks in sandboxes on Agent Substrate. The mentor's environment, [abox](https://github.com/den-vasyliev/abox/tree/feat/ax-studio) (branch `feat/ax-studio`), installs both, plus x-ray and components we do not need, such as kagent and ego.

## Decision

We add only what lab 4 needs to our own [platform](0013-platform.md): Agent Substrate, AX and x-ray. We do not install abox, but use it as a reference for versions and settings.

One image has three modes:

- `full` does everything in one pod, as in lab 2;
- `watcher` watches events, asks the decision model, keeps the memory, and serves the page and the chat. It leaves investigations and reflections to a reasoner;
- `reasoner` does only those, in an AX Task. In another mode, the Task would watch the cluster a second time.

A deployment is either `full`, or a `watcher` with its `reasoner`. The watcher resumes the Task when there is work and suspends it after a minute without. The reasoner asks the watcher for a job over HTTP and sends back the result. [Lab 4](../../lab-4/README.md#3-the-reasoner-as-an-ax-task-that-sleeps) has a picture.

We also run a sample AX sandbox.

## Why

- **A suspended agent sees no events**, so the watcher cannot sleep. An agent that never sleeps gains little from Substrate and blocks a worker. We ran the whole agent as a Task first: it worked, but had no point.
- **The decision model stays in the watcher**, because it decides whether the reasoner is worth waking.
- **The chat stays there too.** It answers live, and needs the issues that the watcher knows.
- **The reasoner asks for work**, instead of being called. The router of Substrate only lets AX itself call into a sandbox, and we did not want to loosen that.

## Consequences

- The sandbox needs no access to the Kubernetes API: the watcher sends the facts along, and the rest goes through the read-only MCP server.
- A Task has no Secret mounts. The AX Gateway adds the API keys to outgoing requests, so the reasoner never has them, and it must list every host that the reasoner calls.
- Waking takes a few seconds. If it fails, the investigation fails and is tried again.
- The reasoner starts from zero each time, so the watcher counts its model calls and sends the count along ([ADR 17](0017-model-limits.md)).
- The watcher and the reasoner do one job at a time.
- AX keeps tasks forever. The deployment owns them: it creates one per version and deletes the older ones. The watcher can only resume and suspend, as a process that reads untrusted logs should not create sandboxes. If it ever needs several reasoners at once, it has to own them.
- Anyone in the cluster who can reach the API of AX can resume and suspend tasks, as it has no login.
- AX is in heavy development and expects breaking changes. We pin the versions of AX, Agent Substrate and x-ray, and image digests.
- Our cluster stays small and we learn how the parts fit, but we install and debug them ourselves. If that takes too long, abox is the fallback.
- Reports at a given time, such as "cluster report in 5 min", are not built. They overlap with [ADR 12](0012-lab-5-temporal-workflows.md).
