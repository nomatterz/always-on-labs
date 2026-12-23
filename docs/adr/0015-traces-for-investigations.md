# 15. Traces for investigations

- Status: Accepted
- Date: 2026-12-22

## Context

Events and logs often do not say why a pod that runs fails, for example its health checks, when the cause is in a service that it calls. Beyla records every request as a trace, and Tempo stores them ([ADR 13](0013-platform.md)). Tempo has an MCP server.

## Decision

- Investigations and the chat get one read-only tool of Tempo, `traceql-metrics-instant`, which counts requests. The prompt has the query that shows which calls of a service fail.
- They do not get its search and trace tools: one search returned 41,000 characters, and the count that answered the same question 370.
- The prompt says to use it only if events and logs do not explain the problem, and not for pods that never started.
- The reflection loop does not get it, as it cannot look into the cluster. Its input has the failure rates of the service map.
- It is optional (`--tempo-mcp-url`). If Tempo is down, the investigation goes on without it.

## Consequences

- The agent sees which calls fail and with what kind of error, but not what happened inside a single request.
- Failures without a Kubernetes warning still go unnoticed, because only warnings start an investigation ([ADR 2](0002-event-trigger.md)).
- The agent does not open the extra stream on which an MCP server can send messages, because Tempo never answers it and that blocked the agent.
- The prompt, not code, limits a query to the cluster of the problem.
