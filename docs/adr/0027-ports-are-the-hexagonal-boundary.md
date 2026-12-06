# ADR 0027: Ports are the hexagonal boundary

## Status

Accepted — amends ADR 0004 and ADR 0023.

## Principles touched

I4, I5

## Context

ADR 0004 treated `internal/adapters` as the secondary port layer. The package
also contained the concrete git, file, and process clients, and domain
packages imported it. Depguard's pure rules only banned other `internal`
imports, so domain code could still reach I/O by calling those clients.
Agents copy the imports that already exist.

## Decision

1. **`internal/ports`** holds interfaces and plain values only. It does not
   import `os`, `os/exec`, `net`, `net/http`, `io/fs`, or
   `internal/adapters`, and it exports no client or constructor.
2. **Concrete adapters** stay in `internal/adapters`. Only `cmd/` and adapter
   tests import that package. `cmd` wires them into `ports.IO`.
3. **Domain packages** that previously imported `internal/adapters` import
   `internal/ports` and receive the port from the caller. Tests pass fakes
   (`internal/portfake`, `internal/gittest`) instead of the concrete clients.
4. **Fences.** `depguard` rules `adapters-composition-root` and `ports-no-io`
   fail the build on a violation. Domain allow-lists that named `adapters`
   now name `ports`. `decompose-boundary` allows `ports` so plan apply can
   append through the log port. That allow is the composition of an existing
   write, not a new domain dependency on a concrete client.

## Consequences

`make lint` rejects a domain import of `internal/adapters` and an I/O import
from `internal/ports`. Moving command logic out of `cmd/` is a later change.
The `time.Now` waiver is unchanged.

The changed-line mutation gate does not score `internal/portfake` or
`internal/gittest`. Those packages are the test doubles for this boundary.
The concrete behavior they mirror stays in `internal/adapters`, which the
gate still scores.
