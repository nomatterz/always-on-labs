# 11. Lab 4: run the same agent in the cluster and on AX

- Status: Accepted
- Date: 2026-12-22, changed on 2026-12-24

## Context

Lab 4 uses [AX](https://github.com/google/ax), which runs agents as Tasks in sandboxes. Agent Substrate below it starts, suspends and resumes these sandboxes; AX adds the tasks, the allowed hosts and the keys, and is the only one that our agent talks to. The mentor's environment, [abox](https://github.com/den-vasyliev/abox/tree/feat/ax-studio) (branch `feat/ax-studio`), installs both, plus x-ray and components we do not need, such as kagent and ego.

## Decision

We add only what lab 4 needs to our own [platform](0013-platform.md): Agent Substrate, AX and x-ray. We do not install abox, but use it as a reference for versions and settings.

One image has three modes:

- `full` does everything in one pod, as in lab 2;
- `watcher` watches events, asks the decision model, keeps the memory, and serves the page. It leaves all reasoning to a reasoner: investigations, reflections and the chat;
- `reasoner` does only that, in a sandbox, which is an AX Task. In another mode, the Task would watch the cluster a second time.

A deployment is either `full`, or a `watcher` that **makes a sandbox for each investigation and each reflection**, as in the mentor's agent. The sandbox does this one job. Then the watcher suspends it, and keeps the 10 newest to look at in AX Studio. The chat has one sandbox, which sleeps after a minute without a question, so that an answer does not wait for a new one. The reasoner asks the watcher for its job over HTTP and sends back the result. [Lab 4](../../lab-4/README.md#the-sandboxes) has a picture.

`make full` and `make watcher` switch between the two, each with or without Temporal ([ADR 12](0012-lab-5-temporal-workflows.md)). All about sandboxes is in the package `internal/sandbox`, which knows nothing about jobs. The mode `full` does not use it.

We also run a sample AX sandbox.

## Why

- **A suspended agent sees no events**, so the watcher cannot sleep. An agent that never sleeps gains little from Substrate and always holds its CPU and memory on a worker. We ran the whole agent as a Task first: it worked, but had no point.
- **The decision model stays in the watcher**, because it decides whether the reasoner is worth waking.
- **The chat is in the reasoner**, because it is reasoning too: the same model and tools, and the same untrusted text from logs. We first left it in the watcher, which then still needed all keys and tools. It gets the issues that the watcher knows over MCP.
- **The reasoner asks for work**, instead of being called. The router of Substrate only lets AX itself call into a sandbox, and we did not want to loosen that.
- **One sandbox for each job**, so that each starts clean: if text from a log takes over an investigation, that ends with it. Several problems are also investigated at the same time, 3 by default. We first had two sandboxes that were used again and again. That was less code, but had neither.
- **Two kinds**, because they need different things. An investigation, and the chat, must reach Kubernetes, GitHub and traces, and read logs that anyone can write to. A reflection decides what the memory keeps, and only reaches x-ray. Each can also have its own model.

## Consequences

- The sandbox needs no access to the Kubernetes API: the watcher sends the facts along, and the rest goes through the read-only MCP server.
- A Task has no Secret mounts. The AX Gateway adds the API keys to outgoing requests, so the reasoner never has them, and it must list every host that the reasoner calls.
- A new sandbox takes about a second. If that fails, the investigation fails and is tried again.
- The watcher has no GitHub token. It still has the key of Gemini, for the decision model.
- There is no voice in this mode ([ADR 18](0018-voice.md)).
- The reasoner starts from zero each time, so the watcher counts its model calls and sends the count along ([ADR 17](0017-model-limits.md)).
- Each sandbox counts its model calls against the limits per minute alone, so 3 investigations at once can exceed the limit of the provider. It then refuses a call, which is tried again.
- When the watcher stops, it starts no new work and suspends the sandboxes. After a restart, an investigation goes on in a new one, as Temporal has its steps. Without Temporal, it starts again.
- AX keeps tasks forever, so the watcher deletes old ones. It makes tasks only from the templates of the deployment, and what a sandbox may reach is in an AX Gateway, which the watcher does not touch.
- The API of AX has no login. A NetworkPolicy keeps the sandboxes away from it, but anyone else in the cluster can make tasks.
- AX is in heavy development and expects breaking changes. We pin the versions of AX, Agent Substrate and x-ray, and image digests.
- Our cluster stays small and we learn how the parts fit, but we install and debug them ourselves. If that takes too long, abox is the fallback.
- A "cluster report in 5 min" came with lab 5 ([ADR 12](0012-lab-5-temporal-workflows.md)).
