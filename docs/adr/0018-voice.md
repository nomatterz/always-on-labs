# 18. Voice answers from memory first

- Status: Accepted
- Date: 2026-12-22

## Context

A spoken conversation needs answers within a second or two, and Google charges each turn for the whole conversation so far. We tried two other designs:

- the voice model with all Kubernetes tools: one of them returned every event of the cluster, which used 523,000 tokens and led to a wrong answer;
- a voice model that only listens and speaks, and passes each question to the chat: waiting for the chat took 5 to 13 seconds, and voice failed whenever the chat model was overloaded.

## Decision

- A Gemini Live model (`--voice-model`) holds the conversation and answers most questions itself, as in the course agent.
- It gets four small tools of our own MCP server: issues, health, services and dependencies. Their answers are in memory, so they take no other model and do not search the cluster.
- Only what they cannot answer, such as what is in a log, goes to the chat with the tool `ask_agent`.
- The oldest part of a conversation is forgotten after 25,000 tokens, and a conversation ends after 10 minutes (`--voice-max-duration`).
- Our MCP tools do not describe the format of their results, because the models pay for that text each time they run.
- The audio goes through the agent on a WebSocket, so the API key never reaches the browser.

## Consequences

- In a small test with recorded speech, answers started after about 2 seconds, and a run of the model took about 3,000 tokens.
- The microphone is charged while it is on, even in silence.
- The conversation goes through the gateway of the agent like all calls ([ADR 13](0013-platform.md)). For that, the gateway has to speak HTTP/1.1 with Google, and the agent asks for a connection without TLS inside of the cluster.
- Voice works only with Gemini, unlike the rest of the agent ([ADR 7](0007-provider-agnostic-models.md)).
- The limits of [ADR 17](0017-model-limits.md) count a conversation as one request, and can only stop the next one.
- Questions for the chat still take longer.
- Voice is off if the reasoner runs on AX ([ADR 11](0011-lab-4-in-cluster-and-ax.md)). It belongs there, as it uses the tools of the reasoner, but the gateway of Substrate 1.0.0 refuses WebSockets under a rule that adds a key. We tested that on 2026-12-23. The ways around it were not worth it:
  - a `tlsPassthrough` rule lets the WebSocket through, but then the sandbox needs the real key;
  - the audio could stay in the watcher, which would split the reasoning again, or the watcher could forward it and add the key, which is one more part to maintain.

  Substrate 1.1.0 allows WebSockets under such a rule. AX 0.4.0 installs 1.0.0, so we wait for the next AX.
