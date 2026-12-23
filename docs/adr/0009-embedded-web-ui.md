# 9. One small web page embedded in the binary

- Status: Accepted
- Date: 2026-12-22

## Context

We need to see what the agent found and ask it questions, in every lab, without a separate frontend project.

## Decision

The agent serves one small page with:

- an activity pane for the last hour (`--history`), with a row for each component: watcher, decision model, investigator and reflection loop. Each has a number, and a bar of its own scale that shows the outcomes. It is not a funnel, because the rows count different things (events, problems, runs), and only part of the problems are investigated. Below the events, all copies of a pod count as one problem. Each part filters the table below it;
- an events pane with the last 500 warning events as they came in, and what the agent did about each. The other panes count all events;
- a table with search: resource, cluster, outcome with its reason, and last seen. Copies of the same pod share one line, so that 100 resources stay readable;
- an issues pane: how many issues are open now compared to an hour ago, a chart of open issues over that time, and which are new, open or went quiet. An issue is a flagged resource, or all flagged copies of a pod, and is open while its last warning is less than about 15 minutes old;
- what matters most now, from the reflection loop, in the issues pane ([ADR 6](0006-two-stage-model-pipeline.md)). Only patterns of resources with an open issue are next to it. All patterns are in a folded list further down, one line each, as most have nothing to do with what is open;
- a map pane: the measured service map ([ADR 14](0014-service-map.md)), a dot for each service, with arrows to what it calls, failing connections and open issues. Clicking a dot shows its connections and call rates. Connected services are placed close together, not in columns, because the arrows already show who calls whom. The layout is about 100 lines of our own JavaScript, because a graph library would be the only dependency of the page;
- an issue detail: events, decision verdict, reasoning finding and its tool calls. If there is no finding, the button "Investigate" asks for one ([ADR 6](0006-two-stage-model-pipeline.md));
- one chat for all clusters, answered by the reasoning model with the same read-only tools and those of our own MCP server. The button "Ask about this" on an issue opens it with that issue, to ask what the finding does not answer. Answers appear while they are written, sent as one JSON object per line. "Talk", which is hidden if there is no voice, holds a spoken conversation in the same chat with a Gemini Live model ([ADR 18](0018-voice.md)). The chat does not get the Kubernetes tools that list the events or pods of all namespaces: one question used 500,000 tokens with them, and old events were taken for the current state.

No UI frameworks, because one page does not need them, and there is nothing to build or update: plain HTML, CSS and vanilla JS, embedded with `go:embed`, no build step. We start with this and extend it later.

## Consequences

- One binary and one image contain everything; labs 4 and 5 get the UI for free.
- Tool calls and verdicts must be stored on the issue, not only logged.
- Event, model and tool text is untrusted, so the page inserts it as text, never as HTML.
- No authentication is planned. The page shows cluster data and the chat spends model tokens, so it is only served on this Mac, at `localhost` or `triage.localhost`. The agent refuses other host names and requests from other websites, and a NetworkPolicy lets in only the gateway. Other pods could still come through the gateway ([ADR 13](0013-platform.md)).
- The table shows the resource, such as a pod, and not its service. An Event does not name the service.
- Chats live in the browser tab and are lost when it is closed.
