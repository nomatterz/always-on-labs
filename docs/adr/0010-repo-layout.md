# 10. One repo, with one folder for the agent and one for each lab

- Status: Accepted
- Date: 2026-12-22, changed on 2026-12-24

## Context

Three labs count for the certificate: 2, 4 and 5. They build on the same agent, and each must be reproducible by a reviewer.

## Decision

- `agent` has everything about the agent: code, manifests and settings. Labs share it, so it belongs to none of them. A manifest changes together with the program that it starts, so there is no separate folder for manifests.
- `platform` has everything that brings up the cluster and its monitoring, independent of the agent.
- `lab-2`, `lab-4` and `lab-5` only have a README: what we added and what it brings, each requirement with how to check it, and how we tested. So a reviewer finds each lab at once.
- `OPEN_ITEMS.md` has what is not decided. Decisions are in the ADRs.
- The two Makefiles are the instructions. READMEs name their targets instead of repeating the commands, and do not paste logs, which prove nothing and get outdated.
- Everything runs on one MacBook: arm64, in one local kind cluster of our own that grows from lab to lab. [abox](https://github.com/den-vasyliev/abox/tree/feat/ax-studio), the mentor's environment, is a reference for versions and settings, not a dependency.

## Alternatives

- **The code in `lab-2`:** we had this first. Later labs changed "lab 2", and readers looked for the code of lab 4 in vain.

## Consequences

- There is one agent, with no copies to keep in sync.
- Later labs change the same code, so what lab 2 needs must keep working with the new options off. A Git tag per finished lab would preserve what was submitted.
- The Makefiles pin versions and install what is needed. The image of the agent is also built for Intel, but the rest is only tested on a Mac with Apple Silicon.
