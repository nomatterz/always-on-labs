# 16. Traces of the agent in Phoenix

- Status: Accepted
- Date: 2026-12-22

## Context

Logs and the web page show what the agent decided, but not why: which prompt a model got, which tools it called, how long that took and what it cost. We need this to improve prompts and rules, and to find out why the agent got stuck.

## Decision

- [Phoenix](https://arize.com/docs/phoenix) runs in the platform, at http://phoenix.localhost.
- The agent sends OpenTelemetry traces, so another tool that understands them can replace Phoenix. The standard `OTEL_*` env vars configure it, and without `OTEL_EXPORTER_OTLP_ENDPOINT` nothing is sent.
- There is one trace for each resource with warnings: the first decision, later ones, and the investigation. It ends when the agent forgets the resource or restarts. A reflection is about all resources, so it has its own trace, as chat answers do. Phoenix groups all traces of a resource as a session. ADK records the model and tool calls in them. A decision shows how likely the model found each answer.
- The package `tracing` is the only one that knows the exporter. With Temporal, it makes sure that a workflow that runs again after a restart does not record its finished steps twice.
- Prompts, tool results and answers are recorded too (`OTEL_INSTRUMENTATION_GENAI_CAPTURE_MESSAGE_CONTENT`).

## Consequences

- Traces can contain pod logs, and we turned off the login of Phoenix, which is on by default. That is fine on a local test cluster. Elsewhere, remove `PHOENIX_ENABLE_AUTH` and give the agent an API key.
- If Phoenix is down, the agent works on, logs a warning and drops those traces.
- Tempo keeps the traces of the shop, Phoenix those of the agent. The two are not connected.
