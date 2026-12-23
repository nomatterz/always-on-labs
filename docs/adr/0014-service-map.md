# 14. A measured service map

- Status: Accepted
- Date: 2026-12-22

## Context

The agent needs to know which service calls which ([ADR 13](0013-platform.md)). The mentor's agent looks this up in x-ray, in a map that was prepared beforehand. Such a map gets outdated, and having a model rebuild it costs model calls.

## Decision

- The agent reads the connections that Beyla measured from VictoriaMetrics every minute, and keeps the map in memory. This uses no model.
- A connection stays on the map for 24 hours after its last call, because a broken service makes no calls.
- The package `servicemap` is generic: it takes connections from any source. Beyla's queries and labels are in `servicemap/beyla`, so another source, such as x-ray, is one more function.
- Other agents can read the map with the MCP tools `get_services` and `get_dependencies`.
- Services that nothing really depends on, such as a telemetry collector, are left out with `--ignore-services`.

## Consequences

- Connections that were not used in the last 24 hours are missing.
- Beyla cannot read requests on connections that were opened before it started. After a restart of Beyla, long-lived ones, such as those to Kafka, only stay on the map for 24 hours unless the client reconnects. On a new cluster, install Beyla before the applications, as `make all` in `platform` does.
- The map does not know how important a service is.
- If VictoriaMetrics is down, the agent keeps the last map. If VictoriaMetrics loses its data, the map starts again from nothing.
- The decision model, investigations, the reflection loop and the chat get the facts about the service in question with their input, at no extra requests ([ADR 6](0006-two-stage-model-pipeline.md)). The mentor's agent does the same for decisions, but withholds the blast radius.
- A pod is matched to its service by name, without the endings that Kubernetes generates.
