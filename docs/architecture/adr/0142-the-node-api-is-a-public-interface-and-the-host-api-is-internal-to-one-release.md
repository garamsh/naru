# ADR 0142: the Node API is a public interface and the host API is internal to one release

> Status: accepted
> Date: 2026-12-06

Append-only: once merged, the body below is not rewritten. A fact later found wrong is corrected in an appended note, not edited out; a revised decision is a new ADR that supersedes this one.

Drafted for garamsh/naru#480, part of goal garamsh/naru#510. It follows [ADR 0108](./0108-orch-serves-a-versioned-machine-api-that-names-machines-and-never-hosts-to-callers-holding-a-signer-issued-caller-certificate.md) item 2, which made the Machine API the public interface, and it leaves [ADR 0017](./0017-the-node-api-is-served-by-init-over-mutual-tls-from-its-own-authority-and-naructl-is-its-client.md) and [ADR 0107](./0107-an-exposed-ports-protocol-is-one-type-spelled-tcp-or-udp-in-lib-wire-that-orchs-api-the-host-api-and-hostd-share-amending-adr-0085-items-4-and-6.md) standing. The PM decides by merging; the options below are what the choice was made from.

## Context

- `docs/convention/interfaces.md` binds a boundary between components built, released or deployed separately: a versioned public interface, a conformance test, more than one implementation, and stated compatibility rules. It does not bind a boundary inside one build and one release.
- The Machine API meets it (ADR 0108 item 2, ADR 0134). The host API and the Node API do not state compatibility rules, are not versioned apart from the release, and have no specification beyond the responsibility documents; `lib/hostapi/hostapitest` checks exposures only.
- The host API's callers in this repository are orch (`orch/internal/hostclient`), `naructl` (`naructl/internal/client/host.go`) and the QEMU tests' `hostcli` (`tooling/qemu/internal/hostcli`), found by `grep -rln 'hostapi.NewClient' --include=*.go .` run over the repository. Its types and client are `lib/hostapi`, and `naru-hostd` serves it.
- The Node API's one client in this repository is `naructl`'s (`naructl/internal/client`, an internal package), found by `grep -rln '/v1/version' --include=*.go .`. Init serves it from `lib/init/api`.
- The host API is shaped by what orch needs of a host: fencing with a leader token, boot sets, disk export and import for moves, routes and exposures (host.md). The Node API is shaped by what an operator needs of a Node: read it, apply a configuration, upgrade, reboot (init.md).
- garamsh/discussions Discussion #6 asks that naru be usable without garam, customisable and embeddable, with interface completeness the core quality bar.

## Decision

1. **The Node API is a public interface.** It gets a specification with numbered requirements and spec releases, an answer that tells a caller the release and what the Node holds, an OpenAPI description checked against the Go types, a conformance test with a second implementation, a client in a `lib/` module, and the compatibility rules of `docs/convention/interfaces.md`, each as the Machine API has them. Its roles, mutual TLS and routes stand as ADR 0017 and 0125 made them.
2. **The host API is internal to one release.** It is the contract between `naru-hostd` and orch, and between `naru-hostd` and the tools of this repository, of the same release; it carries no compatibility promise across releases and a caller outside the repository does not rely on it. A caller that wants to run a Machine uses the Machine API.
3. **What "internal to one release" says.** `lib/hostapi` stays a public Go module, because `host/`, `orch/`, `naructl/` and `tooling/` import it (structure.md: a `lib/` module's packages are public), and its README says it is not a public interface. A change to the host API is made in one pull request that changes hostd and every caller, and ADR 0107's `hostapitest` stays as the check of the boundary its callers share.

## Options considered

- **Both internal.** The smallest change, and it leaves the one interface an operator's own tooling needs, the Node API, without a promise. A tool that applies a configuration or an upgrade would depend on whatever the release of its day does.
- **Both public.** Every call of the host API would be held to a version, a conformance test and a second implementation. Its shape follows orch's moves and fences, which no other control plane is built to use, so the promise would constrain orch's design for no caller; and a second implementation of hostd would have to run mvmd's microVMs as hostd does.
- **Node API public, host API internal (taken).** The Node API has callers beyond naru's own: any tool that installs, configures, upgrades or observes a Node, which the project gives the operator no other way to do. The host API has one caller design, orch's.
- **Host API public, Node API internal.** An outside control plane could replace orch, but nothing asks for one while the Machine API is the supported way in, and a Node could not be driven without `naructl`.

## Consequences

- host.md and init.md state the decision; `lib/hostapi`'s README says the host API is internal to one release.
- Each of these follow-ups is filed by the PM on accepting this decision, and none is done here:
  - **Node API specification.** Numbered requirements and compatibility rules in init.md, spec releases, and an answer to a caller that names the release and capabilities (an addition to `GET /v1/version` or a call beside it).
  - **Node API OpenAPI description.** A file checked against the Go types by a test `make ci` runs, as ADR 0134 item 4 did for the Machine API.
  - **Node API library.** The types and the client move from `lib/init/api` and `naructl/internal/client` to a `lib/` module a tool outside the repository requires; its place in structure.md is decided by that issue's ADR.
  - **Node API conformance.** A `nodeapitest` that runs through the client alone, a `conformance.md` that maps each requirement to a scenario, and an in-memory implementation that passes it, as the second beside init.
- An orch and a hostd of different releases are supported only for the length of an upgrade. How long that is, and in which order the hosts and the control hosts are upgraded, is not decided here.

## Signs the decision was wrong

- A control plane other than orch is built on the host API, or a request for one is made.
- A tool outside the repository needs a host API call to do what the Machine API and the Node API do not offer.
- Callers of the Node API probe for calls instead of reading the spec release.
