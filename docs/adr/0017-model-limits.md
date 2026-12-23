# 17. Limits for model use

- Status: Accepted
- Date: 2026-12-22

## Context

An investigation or a burst of warnings can use up the quota of a model in a minute or a day. The provider then refuses calls in the middle of an investigation, and the calls made so far are wasted.

## Decision

- The agent has its own limits for each model: requests per minute, tokens per minute and requests per day. `--model-limits` or `MODEL_LIMITS` sets them, `*` stands for all other models, and 0 is unlimited.
- At a limit per minute, a call waits until there is room, if its deadline allows that. At the limit per day, it fails before it reaches the provider, and the error says when the limit resets.
- The defaults are our own caution, not the quota of the provider, which depends on the account.
- The page and the MCP tool `get_usage` show the usage next to the limits.

## Consequences

- The day starts at midnight UTC. The provider may reset its quota at another time.
- Tokens are only known after a call, so the last one in a minute can exceed the limit.
- The counts start at zero when the agent restarts. x-ray does not keep them ([ADR 20](0020-memory-in-x-ray.md)).
- If the reasoner runs apart from the watcher ([ADR 11](0011-lab-4-in-cluster-and-ax.md)), the watcher keeps the counts and sends them along with each job. If a job never comes back, its calls are not counted. The investigator and the reflector do not see each other's calls while they work, so together they can exceed the limit per minute by the few calls of a reflection.
- When the decision model reaches its limit for the day, problems count as ongoing until it answers again (ADR 6), so severe ones are still investigated.
