# The embedder of x-ray for Apple Silicon. The one of its chart is only built for
# Intel, and takes 20 seconds for a short text in emulation.
FROM --platform=linux/amd64 ghcr.io/triageagent-dev/nomic-embed:v1.18.1-4ccc0ff AS model

FROM ghcr.io/ggml-org/llama.cpp:server@sha256:f023d5250214d4f28efa3edba6d095d8fe60cd8717d18f195135bf51827c4170
COPY --from=model /models/model.gguf /models/model.gguf
