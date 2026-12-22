# 7. Provider-agnostic models

- Status: Proposed
- Date: 2026-12-22

## Context

We must be able to switch model provider at any time. This is an important requirement: Google is only today's default, and the project must not be Gemini-centric.

## Decision

**Reasoning model:** Google ADK, with the provider, model and base URL set by flags, and the API key from an env var named by flag. `--llm-provider` picks one of two ADK clients:

- `gemini`: ADK's native Gemini client, today's default;
- `openai`: any OpenAI-compatible endpoint, such as LiteLLM, OpenAI, OpenRouter, Ollama or vLLM.

Gemini needs its own client because it rejects tool calls that come back without its thought signature, and ADK's OpenAI client drops it. We tested this with ADK Go 2.11.0 and `gemini-4-hydrogen`: the native client worked, the OpenAI one got error 400.

**Decision step:** one small interface, `decision.Model`, with two implementations, picked by the `--decision-api` flag:

- `gemini-decision-1` through Google's genai SDK (Decisions API);
- any chat model, using structured output through the OpenAI-compatible Go SDK.

## Consequences

- Switching provider is a change of flags and a key. With the chat model, nothing calls Google, except voice: it works only with Gemini ([ADR 18](0018-voice.md)), and is off without a Gemini key.
- Google-specific code stays in `internal/decision` and `internal/reasoning`. Provider names do not appear in other packages, issue fields or the UI.
- ADK marks its OpenAI client as experimental, so we pin the ADK version and test before upgrading.
- Only features common to compatible endpoints are used. The chosen model must support tool calls, and structured output for decisions; quality will vary, especially with small local models.
- The Decisions API returns a choice with probabilities and confidence, not a written explanation. The shared verdict type must not require one.
- Both implementations, and one non-Google endpoint, should be tested so that switching stays real.
- In an AX Task, the egress rules must also allow the new provider's host ([ADR 11](0011-lab-4-in-cluster-and-ax.md)).
