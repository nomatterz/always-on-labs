# Architecture decision records

Decisions for the always-on cluster triage agent and the three certificate labs (2, 4 and 5). All are **Proposed**, dated 2026-12-22, pending review.

| ADR | Decision | Labs |
|---|---|---|
| [1](0001-build-our-own-triage-agent.md) | Build our own cluster triage agent in Go | 2, 4, 5 |
| [2](0002-event-trigger.md) | Trigger on Kubernetes Warning events with informers | 2, 4, 5 |
| [3](0003-multi-cluster.md) | Watch several clusters from one kubeconfig | 2, 4, 5 |
| [4](0004-configuration-and-logging.md) | Flags for configuration, env vars for secrets, JSON logs | 2, 4, 5 |
| [5](0005-code-and-libraries.md) | Minimal, idiomatic Go and Kubernetes code | 2, 4, 5 |
| [6](0006-two-stage-model-pipeline.md) | Two-stage model pipeline and reflection loop | 2, 4, 5 |
| [7](0007-provider-agnostic-models.md) | Provider-agnostic models | 2, 4, 5 |
| [8](0008-read-only-mcp-tools.md) | Read-only MCP tools and no secrets in Git | 2, 4, 5 |
| [9](0009-embedded-web-ui.md) | One small web page embedded in the binary | 2, 4, 5 |
| [10](0010-repo-layout.md) | One repo, one folder per certificate lab | 2, 4, 5 |
| [11](0011-lab-4-in-cluster-and-ax.md) | Run the same agent in the cluster and on AX | 4 |
| [12](0012-lab-5-temporal-workflows.md) | Optional Temporal workflows | 5 |
| [13](0013-platform.md) | A local platform with eBPF monitoring | 2, 4, 5 |
| [14](0014-service-map.md) | A measured service map | 2, 4, 5 |
| [15](0015-traces-for-investigations.md) | Traces for investigations | 2, 4, 5 |
| [16](0016-traces-of-the-agent.md) | Traces of the agent in Phoenix | 2, 4, 5 |
| [17](0017-model-limits.md) | Limits for model use | 2, 4, 5 |
| [18](0018-voice.md) | Voice answers from memory first | 2, 4, 5 |
| [19](0019-large-tool-results.md) | Keep large tool results out of the prompt | 2, 4, 5 |
| [20](0020-memory-in-x-ray.md) | Keep only facts in x-ray | 4, 5 |

## Still open

- How the AX Task gets its kubeconfig and keys, since it cannot mount Secrets ([ADR 11](0011-lab-4-in-cluster-and-ax.md)).
