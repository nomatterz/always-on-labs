# 19. Keep large tool results out of the prompt

- Status: Proposed
- Date: 2026-12-22

## Context

We do not control what MCP servers return. One call for the releases of a GitHub project returned 356 KB, about 105,000 tokens. The model is sent every earlier result again at each step, so one such result can use up the tokens for a minute and most of the cost of an investigation. Hiding single tools does not help with the next server.

## Decision

- A hook after each tool call checks the size of the result, whichever server it came from. Over `--reasoning-max-tool-result` (default 16,000 bytes, about 4,000 tokens), the agent saves the result and gives the model its first 2,000 bytes and an id.
- The model searches the saved result by regular expression, like grep, or reads on from a line, with the tool `agent_read_result`. One read returns at most about half of the limit.
- These searches do not count towards the limits for tool calls and model calls, because they only read what the agent already has. So that a confused model cannot search forever, this holds for as many searches as `--reasoning-max-tool-calls` allows; further ones count.
- JSON is saved with one line per value, such as `[3].tag_name = "v1.0.1"`, and the model is told the names of the fields. So the same search also queries JSON, by field, position or value.
- Results are saved as files in the temporary folder, not in memory, which is limited to 256 MB. In the cluster that is an `emptyDir` volume; the rest of the container stays read-only. The files are deleted when the investigation, reflection or chat question ends.

## Alternatives

- **Hide the expensive tools:** needs a new exception for each server, and takes away tools that are useful with a search.
- **Only cut results:** cheaper still, but the model could never see the rest.
- **ADK's `load_artifacts`:** puts the whole stored result back into the prompt.
- **A query language, jq or JMESPath:** short queries can use up all memory. In our tests, 50 characters of jq used over 3 GB, and 159 characters of JMESPath 1 GB on a list of ten numbers. The model reads logs and events that anyone can have written, so it could be made to send such a query and kill the agent. A search by regular expression needs time and memory in proportion to the result.

## Consequences

- In the lab task, the model call after the 356 KB result went from 116,000 to about 18,000 tokens.
- It works for every MCP server, also for ones that we add later.

Drawbacks:

- The model can miss something that is neither in the preview nor matched by its search, and it may answer from the preview without searching. In one run it named only the newest release, not the closest one.
- Each search needs another model call, with all earlier results. It does not count towards the limits of the investigation, so one with many searches can cost up to 10 model calls more. It does count towards the limits per minute and day ([ADR 17](0017-model-limits.md)).
- To filter by one field and read another, such as the names of all failed pods, takes the model two searches.
- The tool and the hint add some tokens to each model call, also when no result is large.
- Results just under the limit still go to the model in full, and again at each step.
- The hook only sees a result once it is in memory. It saves tokens, but does not protect the agent from a server that returns hundreds of megabytes.
- Tool results, such as pod logs, are on the disk of the node while the task runs. If the agent crashes, they stay until its pod is replaced.
- If the files exceed the 256 MB of the volume, Kubernetes replaces the pod, and the agent loses what it has in memory. At 10 tool calls per task this is unlikely.

Voice does not use the hook: its model gets only our own tools, whose results are small. What it passes on to `ask_agent` does.
