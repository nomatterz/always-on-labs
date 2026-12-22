# 13. A local platform with eBPF monitoring

- Status: Proposed
- Date: 2026-12-22

## Context

How serious a problem is depends on what relies on the broken service, so the agent needs a service map. A guessed map is worse than none. The agent also needs a realistic application to be tested on.

## Decision

The `platform` folder brings up one kind cluster with three nodes, independent of the agent:

- **Beyla** watches the traffic with eBPF and reports metrics and traces, without changes to the applications. It is Grafana's distribution of OpenTelemetry's eBPF agent (OBI), which could replace it. Coroot's agent and Caretta were the alternatives.
- **VictoriaMetrics** stores the metrics. It is lighter than Prometheus and answers the same queries.
- **Tempo** stores the traces, for finding where an error started. The agent counts failed requests in them through its MCP server ([ADR 15](0015-traces-for-investigations.md)).
- **Grafana** shows both.
- **Phoenix** shows the traces of the agent itself ([ADR 16](0016-traces-of-the-agent.md)).
- **metrics-server** shows the CPU and memory in use now, in `kubectl top` and tools like k9s, because the cluster has to fit on a laptop. The agent does not use it.
- **agentgateway** serves the web pages at `http://<name>.localhost`. The mentor's environment uses it too, and it can also route MCP and model traffic, which may help in lab 4.
- The **OpenTelemetry demo** is the test application: about 20 services, and switches that break them. We install only the application and throw away what it reports about itself, so that Beyla is the only source. Its built-in OpenTelemetry still passes trace IDs along, which most applications do not, so traces of others will be less complete.

The service map comes from the metrics ([ADR 14](0014-service-map.md)). x-ray, in lab 4, is for memory.

## Consequences

- Docker needs 12 GB of memory.
- Beyla runs privileged on every node, and only sees connections that are really used.
- Nothing has a login. The gateway listens only on the Mac, but any pod in the cluster can use it.
- agentgateway needs the experimental Gateway API definitions.
- Image caches outside the cluster make recreating it cheap.
