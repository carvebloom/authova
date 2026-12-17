# Contributing to Authova

Authova uses Apache-2.0. Contributions must be licensed under Apache-2.0; do not copy code with incompatible obligations. Keep changes focused, explain behavior and migration/API compatibility, and add tests for security or state transitions.

Run the repository's check targets before submitting. A passing unit test does not replace real database, protocol, browser or performance evidence. Include the commands and environment for claims you make.

Use [TESTING.md](TESTING.md) for the frozen organization testing policy, actual
discovery rules, layered commands, required fixture configuration and CI mapping.
Choose the smallest sufficient behavioral regression; do not add tests for trivial
forwarding or coverage percentages. Missing required DB/TLS configuration is not PASS.

Use idiomatic Go and strict TypeScript. Keep SQL and driver errors out of domain code; bind every App-owned operation to a verified scope. Public DTOs, secret serialization and transaction ownership must be reviewed. Never log passwords, OTPs, tokens, private keys or provider secrets. Unknown dependencies and unknown commit outcomes must remain explicit failures.

Report vulnerabilities privately to the deployment owner or project maintainer. Before public release the maintainer must enable private vulnerability reporting on the repository. Do not put exploit credentials or private data in public issues.

Public API changes originate in authova-contracts; implementation and Console changes include compatibility checks. Use forward-compatible migrations with an explicit maintenance/rollback plan. Benchmark results include hardware, dataset, distribution, request type, duration, errors and percentiles.

Go error handling follows the frozen organization standard v1.0.1; see
[Authova mappings, diagnostics and exceptions](docs/go-error-handling.md).
Keep safe public projection separate from inspectable causes. Changes must preserve
unknown-write outcomes and include secret-canary plus useful-diagnostic regressions.

New server deployments follow the organization MySQL-first v1 decision; see
[database defaults, compatibility and acceptance](docs/mysql-first.md).

## Application boundaries

Wire dependencies in `internal/application/modules.go` and keep use cases on the
smallest service that owns the operation. A module may use a narrow capability
from the current transaction. Only the transaction owner opens or completes it.
Do not pass an entire `Service` to a new use case just to access one dependency.

| Operation | Entry point | Invariant |
| --- | --- | --- |
| Platform administrator login and changes | `Platform()` | Keep platform sessions separate from application user sessions. |
| Offline recovery | `Recovery()` via `cmd/authova` | Count only confirmed pages. An unknown commit stops the operation without advancing the cursor. |
| Passkey registration and login | `Passkeys()` | Read the snapshot first, verify outside the transaction, then lock and revalidate before consuming the ceremony. |
| External identity callbacks | `Authentication().FinishFederation` | Consume state once before upstream I/O. Recheck current policy and the connection version before binding. |
| Account security pages | `Sessions()` | The transport projects only public fields from the internal read model. |

For authenticated platform mutations, call `Platform().RequireWriter` in the
write transaction before applying the operation-specific role check. It locks
the operator before the management session. Preflight reads alone cannot
authorize the final write. App management writes lock the user before the
session and recheck liveness after acquiring those locks.

Keep request parsing, HTTP error mapping and rendering in `internal/transport`.
Route access mode and method restrictions for OIDC live together in
`internal/protocol/provider.go`. Test changes to these policies alongside
their rejection paths. Run the [quality and MySQL gates](TESTING.md).
