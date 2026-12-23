# 3. Watch several clusters from one kubeconfig

- Status: Proposed
- Date: 2026-12-22

## Context

One agent should cover several clusters, and the same code must run on a laptop (lab 2) and inside a cluster (labs 4 and 5).

## Decision

A kubeconfig is what every Kubernetes tool already uses, so there is no format of our own. The agent reads a supplied one and runs one watcher per context: all contexts, or a list passed by flag.

Every event, issue and finding is tagged with its cluster. In-cluster, the kubeconfig is mounted from a ConfigMap, because it holds no credentials: it points to the token of the pod itself. A kubeconfig that holds tokens, such as those of other clusters, must be mounted from a Secret instead.

## Consequences

- Adding a cluster means adding a context, not deploying another agent.
- The cluster is part of a record's identity: the same resource name in two clusters is two records.
- An unreachable cluster must not stop the other watchers.
- MCP tool calls must target the cluster of the issue under investigation.
- A local kind kubeconfig points at `127.0.0.1`, which does not work from a pod. The mounted one needs an address reachable in-cluster and its own read-only credentials.
- An AX Task cannot mount a Secret; see [ADR 11](0011-lab-4-in-cluster-and-ax.md).
