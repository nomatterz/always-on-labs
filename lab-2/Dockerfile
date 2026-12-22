# make build compiles the agent on the Mac, so that Docker keeps no copies of Go's caches.
FROM gcr.io/distroless/static-debian12:nonroot
LABEL app=triage-agent
COPY bin/agent /agent
ENTRYPOINT ["/agent"]
