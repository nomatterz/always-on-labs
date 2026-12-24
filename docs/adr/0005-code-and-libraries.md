# 5. Minimal, idiomatic Go and Kubernetes code

- Status: Accepted
- Date: 2026-12-22

## Context

The code is for learning and will be reviewed, so it should be small, and familiar to a Go or Kubernetes developer.

## Decision

- `cmd/` and `internal/` layout.
- Rate-limited work queues, graceful shutdown, health probes, read-only RBAC and a non-root image.
- The image is built in two stages: Go compiles in the first, and only the program goes into the second, which has no shell. So nobody needs Go to build it, and one command builds it for ARM and Intel.
- Use libraries instead of reimplementing logging, flags and the like: client-go, zerolog, stdlib `flag`, the official MCP Go SDK (`modelcontextprotocol/go-sdk`) and the Prometheus client, plus Google ADK for the reasoning loop and the model SDKs from [ADR 7](0007-provider-agnostic-models.md) and the Temporal Go SDK for lab 5.
- Interfaces only where they pay off: model calls, MCP tool calls, and what runs the sandboxes. For the reasoning model these are ADK's own. Plain structs elsewhere.
- ADK runs the reasoning loop: it calls the model and the MCP tools in turns, streams answers, holds spoken conversations and records traces, which we would otherwise write ourselves. The course agent uses it too, so the two are easy to compare.
- ADK is used only in `internal/reasoning`, which takes a record and returns a finding. No ADK type leaves it, and `make test` fails if another package imports ADK.
- The same holds for the others: AX is used only in `internal/sandbox`. Temporal is used in `internal/durable`, and where each call of an agent becomes a step, in `internal/reasoning`.

## Consequences

- Model and tool calls can be faked in tests; the rest is tested directly.
- The probes, shutdown and permissions for running in a cluster are there from the start.
- We write the informer and queue wiring ourselves on client-go, which is more code than a framework but shows how controllers work.
- ADK or AX can be replaced by rewriting one package, and Temporal can be turned off.
- A new library or interface needs a reason.
