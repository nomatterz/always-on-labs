# 10. One repo, one folder per certificate lab

- Status: Accepted
- Date: 2026-12-22

## Context

Three labs count for the certificate: 2, 4 and 5. They build on the same agent, and each must be reproducible by a reviewer.

## Decision

- One repo with a folder per certificate lab, so that a reviewer finds each lab at once: `lab-2`, `lab-4`, `lab-5`.
- A `platform` folder with everything that brings up the cluster and its monitoring, shared by all labs and independent of the agent.
- The agent's code lives in `lab-2`; labs 4 and 5 reuse it.
- Each README is instructions to launch everything and reproduce the results, not pasted logs, which prove nothing and get outdated.
- Everything runs on one MacBook: arm64, in one local kind cluster of our own that grows from lab to lab. [abox](https://github.com/den-vasyliev/abox/tree/feat/ax-studio), the mentor's environment, is a reference for versions and settings, not a dependency.

## Consequences

- There is one agent, with no copies to keep in sync.
- Go does not allow importing `lab-2/internal` from the other folders. Labs 4 and 5 therefore reuse the binary and image, not the packages: new agent code, including lab 5 workflows, goes into `lab-2`, while `lab-4` and `lab-5` hold manifests, scripts and instructions.
- Later labs change lab 2's code, so lab 2 must keep working with the new options off. A Git tag per finished lab would preserve what was submitted.
- READMEs pin versions and list prerequisites. Other platforms are not tested.
