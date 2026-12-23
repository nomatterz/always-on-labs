# 11. Lab 4: run the same agent in the cluster and on AX

- Status: Proposed
- Date: 2026-12-22

## Context

Lab 4 uses [AX](https://github.com/google/ax), which runs agents as Tasks in sandboxes on Agent Substrate. The mentor's environment, [abox](https://github.com/den-vasyliev/abox/tree/feat/ax-studio) (branch `feat/ax-studio`), installs both, plus x-ray and components we do not need, such as kagent and ego.

## Decision

We add only what lab 4 needs to our own [platform](0013-platform.md): Agent Substrate, AX and x-ray. We do not install abox, but use it as a reference for versions and settings.

The same agent runs inside the cluster, with no code fork:

- built as an arm64, non-root image and deployed as a pod, which lab 2 already does;
- deployed as an AX Task too;
- configured by the same flags plus mounted Secrets;
- with working access to x-ray and to the Kubernetes and GitHub MCP servers, fixing what is broken;
- with facts about issues saved in x-ray ([ADR 20](0020-memory-in-x-ray.md)).

We also run a sample AX sandbox. Stretch goal: actor management and scheduling, such as "cluster report in 5 min".

## Consequences

- Pod and Task differ only in manifests, so lab 2 must avoid laptop-only assumptions.
- **Mounted Secrets work for the pod but not for the AX Task**, which has no Secret mounts. abox's own agent passes the cluster token as an env value and writes a kubeconfig at start; the AX Gateway adds the API keys to outgoing requests, so the Task never holds them. We need something similar, in an entrypoint and not in the agent.
- The Task's Gateway must allow every host the agent calls: the Kubernetes API, x-ray, GitHub and the model provider.
- The pod and the Task would watch the same cluster and duplicate issues and model cost, so normally only one runs at a time.
- AX is in heavy development and expects breaking changes. We pin the versions of AX, Agent Substrate and x-ray, and image digests.
- Our cluster stays small and we learn how the parts fit, but we install and debug them ourselves. If that takes too long, abox is the fallback.
- The scheduling stretch goal overlaps with [ADR 12](0012-lab-5-temporal-workflows.md).
