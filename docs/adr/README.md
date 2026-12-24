# Architecture decision records

Decisions for the always-on cluster triage agent and the three certificate labs (2, 4 and 5). All are accepted and built.

| ADR | Decision | Why | Labs |
|---|---|---|---|
| [1](0001-build-our-own-triage-agent.md) | Build our own cluster triage agent in Go | We learn how controllers, model pipelines and MCP work, instead of only running a finished agent | 2, 4, 5 |
| [2](0002-event-trigger.md) | Trigger on Kubernetes Warning events with informers | Kubernetes already reports its problems as events, and pushes them to us, so nothing has to be polled | 2, 4, 5 |
| [3](0003-multi-cluster.md) | Watch several clusters from one kubeconfig | One agent covers all clusters, and the same code runs on a laptop and in a pod | 2, 4, 5 |
| [4](0004-configuration-and-logging.md) | Flags for configuration, env vars for secrets, JSON logs | The settings of a running agent are visible in its manifest, its secrets nowhere | 2, 4, 5 |
| [5](0005-code-and-libraries.md) | Minimal, idiomatic Go and Kubernetes code | Small code is easier to review, explain and change | 2, 4, 5 |
| [6](0006-two-stage-model-pipeline.md) | Two-stage model pipeline and reflection loop | Most warnings are harmless, so a cheap model filters before an expensive one investigates | 2, 4, 5 |
| [7](0007-provider-agnostic-models.md) | Provider-agnostic models | We can change provider at any time, because of price, limits or quality | 2, 4, 5 |
| [8](0008-read-only-mcp-tools.md) | Read-only MCP tools and no secrets in Git | A model that reads logs anyone can write must not be able to change anything | 2, 4, 5 |
| [9](0009-embedded-web-ui.md) | One small web page embedded in the binary | We see what the agent does and can ask it, without a separate frontend project | 2, 4, 5 |
| [10](0010-repo-layout.md) | One repo, with one folder for the agent and one for each lab | The labs are stages of one agent, so its code must not exist twice | 2, 4, 5 |
| [11](0011-lab-4-in-cluster-and-ax.md) | One image: everything in a pod, or the watcher as a pod and a sandbox for each investigation | Watching never stops, reasoning is rare: so only the agents that reason are in sandboxes, without the real keys | 4 |
| [12](0012-lab-5-temporal-workflows.md) | Investigations, reflections and schedules as Temporal workflows | After a restart they go on after the last finished step, and no call is paid for again. A schedule is not forgotten | 5 |
| [13](0013-platform.md) | A local platform with eBPF monitoring | The agent needs real services with real failures, on one laptop | 2, 4, 5 |
| [14](0014-service-map.md) | A measured service map | How bad a problem is depends on who needs the service, and a guessed map is worse than none | 2, 4, 5 |
| [15](0015-traces-for-investigations.md) | Traces for investigations | They show which call fails, when events and logs do not | 2, 4, 5 |
| [16](0016-traces-of-the-agent.md) | Traces of the agent in Phoenix | We see why the agent decided something, and what it cost | 2, 4, 5 |
| [17](0017-model-limits.md) | Limits for model use | A burst of warnings must not use up the quota in the middle of an investigation | 2, 4, 5 |
| [18](0018-voice.md) | Voice answers from memory first | Speech needs an answer in about two seconds, and each turn is paid for | 2, 4, 5 |
| [19](0019-large-tool-results.md) | Keep large tool results out of the prompt | One large result can cost more than the rest of the investigation | 2, 4, 5 |
| [20](0020-memory-in-x-ray.md) | Keep facts in x-ray, and turn old ones into patterns | Earlier problems help the next investigation, but a wrong cause would mislead it | 4, 5 |
