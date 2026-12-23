# 12. Lab 5: optional Temporal workflows

- Status: Accepted, not built yet
- Date: 2026-12-22

## Context

Lab 5 covers durable work: jobs that wait, survive restarts and resume. An in-process timer loses its work when the agent restarts.

## Decision

1. Reproduce the course demo.
2. Add a Temporal workflow to our agent, such as "status in 5 minutes", using the Temporal Go SDK.

Temporal saves each step of a workflow, so it goes on after a restart where it stopped. Workflows are an optional component enabled by flag, so the core agent does not depend on Temporal.

## Consequences

- With the flag off, the agent never contacts Temporal, and labs 2 and 4 run without a Temporal server.
- The SDK is still compiled into the single binary; the independence is at run time and in package structure. Only the workflow package imports it.
- Workflow code must be deterministic: model, MCP and Kubernetes calls go into activities that reuse the existing agent code.
- Activities can be retried, so they must be safe to repeat. Read-only tools help; model calls may be paid for twice.
- Lab 5 adds a local Temporal server to what the MacBook runs.
