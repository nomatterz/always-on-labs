# 11. Lab 4: run the same agent in the cluster and on AX

- Status: Accepted
- Date: 2026-12-22

## Context

Lab 4 uses [AX](https://github.com/google/ax), which runs agents as Tasks in sandboxes. Agent Substrate below it starts, suspends and resumes these sandboxes; AX adds the tasks, the allowed hosts and the keys, and is the only one that our agent talks to. The mentor's environment, [abox](https://github.com/den-vasyliev/abox/tree/feat/ax-studio) (branch `feat/ax-studio`), installs both, plus x-ray and components we do not need, such as kagent and ego.

## Decision

We add only what lab 4 needs to our own [platform](0013-platform.md): Agent Substrate, AX and x-ray. We do not install abox, but use it as a reference for versions and settings.

One image has three modes:

- `full` does everything in one pod, as in lab 2;
- `watcher` watches events, asks the decision model, keeps the memory, and serves the page. It leaves all reasoning to a reasoner: investigations, reflections and the chat;
- `reasoner` does only that, in an AX Task. In another mode, the Task would watch the cluster a second time. `--jobs` says which part of it.

A deployment is either `full`, or a `watcher` with two Tasks in the mode `reasoner`: the **investigator** investigates and answers the chat, and the **reflector** reviews and organizes the memory. The watcher resumes a Task when there is work for it and suspends it after a minute without. The reasoner asks the watcher for a job over HTTP and sends back the result. [Lab 4](../../lab-4/README.md#3-the-reasoner-as-ax-tasks-that-sleep) has a picture.

We also run a sample AX sandbox.

## Why

- **A suspended agent sees no events**, so the watcher cannot sleep. An agent that never sleeps gains little from Substrate and always holds its CPU and memory on a worker. We ran the whole agent as a Task first: it worked, but had no point.
- **The decision model stays in the watcher**, because it decides whether the reasoner is worth waking.
- **The chat is in the reasoner**, because it is reasoning too: the same model and tools, and the same untrusted text from logs. We first left it in the watcher, which then still needed all keys and tools. It gets the issues that the watcher knows over MCP.
- **The reasoner asks for work**, instead of being called. The router of Substrate only lets AX itself call into a sandbox, and we did not want to loosen that.
- **Two Tasks**, because the two parts need different things. The investigator, which also answers the chat, must reach Kubernetes, GitHub and traces, and reads logs that anyone can write to. The reflector decides what the memory keeps, and only reaches x-ray. Each can also have its own model and wakes only for its own work.

## Consequences

- The sandbox needs no access to the Kubernetes API: the watcher sends the facts along, and the rest goes through the read-only MCP server.
- A Task has no Secret mounts. The AX Gateway adds the API keys to outgoing requests, so the reasoner never has them, and it must list every host that the reasoner calls.
- Waking takes 1 to 3 seconds, also for the first question of a chat. If it fails, the investigation fails and is tried again.
- The watcher has no GitHub token. It still has the key of Gemini, for the decision model.
- There is no voice in this mode ([ADR 18](0018-voice.md)).
- The reasoner starts from zero each time, so the watcher counts its model calls and sends the count along ([ADR 17](0017-model-limits.md)).
- There are three queues, with one job at a time each: investigations, reflections and the chat. So nobody waits for a job of another kind. That is enough while the limit of the model, 10 calls a minute, allows about 3 investigations a minute. For more, raise that limit first, and then let the watcher hand out several jobs to several Tasks. Substrate puts several on one worker, as many as fit into its CPU and memory.
- When the watcher stops, it starts no new work, ends the running jobs and suspends the sandboxes. A sandbox can be suspended in the middle of a job. When it wakes, it asks the new watcher whether the job is still wanted, and drops it if not, so it makes no more model calls for it.
- AX keeps tasks forever. The deployment owns them: it creates two per version and deletes the older ones. The watcher can only resume and suspend, as a process that reads untrusted logs should not create sandboxes. If it ever needs several investigators at once, it has to own them.
- Anyone in the cluster who can reach the API of AX can resume and suspend tasks, as it has no login.
- AX is in heavy development and expects breaking changes. We pin the versions of AX, Agent Substrate and x-ray, and image digests.
- Our cluster stays small and we learn how the parts fit, but we install and debug them ourselves. If that takes too long, abox is the fallback.
- We build no schedules, such as "cluster report in 5 min". Work wakes the reasoner, not the clock: warnings of high severity do at once, and the reflection loop does while there is something to think about. The page always has the latest health summary, so a report on demand would add little.
