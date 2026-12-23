# 4. Flags for configuration, env vars for secrets, JSON logs

- Status: Proposed
- Date: 2026-12-22

## Context

The same binary runs on a laptop, in a pod and as an AX Task. Configuration must be visible and identical in all three, and secrets must not leak into process arguments or logs.

## Decision

- Configuration is by flags, using the Go standard `flag` package. Each flag can also be set by an env var of the same name in capitals, such as `LOG_LEVEL` for `--log-level`. A flag wins over an env var. The standard package is enough for this, so we add no library.
- Secrets come only from env vars, because anyone who lists the processes can read flags, and a Kubernetes Secret can be mounted as env vars.
- Logs are structured JSON, so that they can be filtered by field, from zerolog, with levels debug to error set by `--log-level`.
- Each line carries the cluster, the component and the event or issue it concerns.
- Secrets are never logged.

## Consequences

- `--help` documents the flags, and a manifest shows them in its `args`. The help text must also explain the env vars, and the limits in use are logged at startup.
- Logs can be filtered by cluster or issue.
- The kubeconfig is the one exception to "secrets from env": it is a file, passed by path ([ADR 3](0003-multi-cluster.md)).
- Lines with no cluster or issue, such as startup, omit those fields.
- Event text and tool output can contain sensitive data, so they need care at debug level too.
