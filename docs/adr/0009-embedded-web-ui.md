# 9. One small web page embedded in the binary

- Status: Accepted
- Date: 2026-12-22

## Context

We need to see what the agent found and ask it questions, in every lab, without a separate frontend project.

## Decision

The agent serves one small page: plain HTML, CSS and JavaScript, embedded with `go:embed`. There is no framework and no build step, because one page does not need them. Its [README](../../agent/README.md#the-web-page) describes its panes. What we decided about them:

- **Activity is not a funnel.** Each component has a row with its own scale, because the rows count different things: events, problems and runs.
- **All copies of a pod count as one problem**, so that 100 resources stay readable.
- **Issues show a trend**, not only a state: what is open now compared to an hour ago.
- **Patterns are folded away**, except those of resources with an open issue, as most have nothing to do with what is open.
- **The map places connected services close together**, not in columns, because the arrows already show who calls whom. The layout is about 100 lines of our own, because a graph library would be the only dependency of the page.
- **"Investigate" and "Ask about this" are two buttons.** The first looks for the cause and saves a finding on the issue. The second only opens the chat with that issue, for what the finding does not answer.
- **The chat does not get the Kubernetes tools that list the events or pods of all namespaces:** one question used 500,000 tokens with them, and old events were taken for the current state.

## Consequences

- One binary and one image contain everything.
- Event, model and tool text is untrusted, so the page inserts it as text, never as HTML.
- The page has no login, shows cluster data, and its chat spends model tokens. So it is only served on this Mac, at `localhost` or `triage.localhost`. The agent refuses other host names and requests from other websites, and a NetworkPolicy lets in only the gateways. Other pods could still come through the one of the web pages ([ADR 13](0013-platform.md)).
- The table shows the resource, such as a pod, and not its service. An Event does not name the service.
- Chats live in the browser tab and are lost when it is closed. The results of schedules come back for a day, as Temporal keeps them.
