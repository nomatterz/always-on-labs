# 1. Build our own cluster triage agent in Go

- Status: Accepted
- Date: 2026-12-22

## Context

The course ships a working agent, [triageagent-dev/alwayson](https://github.com/triageagent-dev/alwayson). Running it as is would pass the labs but teach little about controllers, model pipelines or MCP.

## Decision

We build our own always-on cluster triage agent in Go, because Kubernetes and its client library are written in it, and one static binary makes a small image that starts fast. The course repo is a reference only: we read it, but do not fork, import or copy it.

One agent carries through the three certificate labs: built in lab 2, run in the cluster in lab 4, extended with workflows in lab 5.

## Consequences

- We own every part and can explain it, at the cost of more work than deploying the reference.
- Lab 2 choices must already suit labs 4 and 5 (see [ADR 10](0010-repo-layout.md)).
