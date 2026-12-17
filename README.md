# Authova

Apache-2.0 multi-App identity service: OAuth2/OIDC, password/OTP/MFA/Passkey,
external identities, Agent identities/delegation, administration and read-only queries.
The organization directory was introduced in schema v2;
see [scope and qualification](docs/technical-design/15-team-organizations.md).
No general-purpose business permission engine is included.

- [子系统边界、扩展风险与验证入口](docs/subsystem-review.md)
- [数据概览、双人复核、后台报表与审计检索](docs/operations.md)
- [团队管理、项目准入、邀请和退出](docs/team-access.md)
- [Go BFF sign-in example](docs/oidc-consumers.md#go-bff)

This is a **fresh Authova monorepo**. It preserves the three
source workspaces including their uncommitted query API, SDK, CLI, MCP and Skill.
Core and Console run on Kratos; management/query operations use generated
Proto bindings, ordinary repositories use Ent mappings, and reviewed MySQL
migrations execute through OSS Atlas. See the validation report for verified gates
and remaining acceptance limits.

| Directory | Responsibility |
| --- | --- |
| `cmd/authova`, `internal` | Core and separately invoked Worker |
| `console` | independently built Console BFF and frontend |
| `api/authova` | authoritative Proto contracts, compatibility options and generated HTTP bindings |
| `sdk/login` | Confidential Go OIDC login and organization admission |
| `contracts` | derived OpenAPI, Go/TS clients, query CLI/MCP and Skill |
| `internal/ent` | pinned generated typed repository entities |
| `internal/migrations/sql` | reviewed MySQL migrations and Atlas sums |
| `docs/migration` | provenance, decisions, compatibility and acceptance status |

Requires Go 1.27.5; `make build-all` builds all three Go executables from this
checkout alone. `npm --prefix console/web ci && npm --prefix console/web run build`
builds the frontend. Core: `bin/authova serve`; Worker: `bin/authova worker`;
Console: `bin/authova-console`. Each needs its own explicit runtime configuration.
Console communicates only through Core HTTP API and has no Core database/master key.

Authova supports **MySQL 8.4/InnoDB only**. Use a fresh database for local development. No other engine or data directory is automatically converted. Start with [independent MySQL test setup](docs/local-test.md) and [database policy mapping](docs/mysql-first.md).

Historical local migration instance: [isolated run instructions](docs/migration/RUN.md),
[implementation decisions and capability matrix](docs/migration/IMPLEMENTATION.md),
and [current validation report](docs/migration/VALIDATION.md).
The [previous Core README](docs/migration/LEGACY-CORE-README.md) is retained as
historical documentation; its old deployment commands and performance claims are
not acceptance evidence for this repository.

Production deployment and business-data migration remain separate work. Existing
issuers, identities and keys are outside this repository migration.

Schema engineering: [Ent → Atlas review planning](docs/migration/SCHEMA-PLANNING.md), including compound constraints, protected-object fingerprints and MySQL upgrade rehearsals.

The MySQL catalog retains v1–v3. Schema 4 adds indexed audit search, encrypted
review and reporting jobs, and per-app operation policies. Read the
[upgrade and capacity notes](docs/operations.md) before upgrading. Production
approval is separate. [Versioning and prior test instances](docs/migration/VERSIONING.md).

Error handling: [organization v1.0.1 mappings and exceptions](docs/go-error-handling.md), [validation](docs/go-errors-validation.md).
