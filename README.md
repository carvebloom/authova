# Authova

Apache-2.0 multi-App identity service: OAuth2/OIDC, password/OTP/MFA/Passkey,
external identities, Agent identities/delegation, administration and read-only queries.
The organization directory is a schema-v2 implementation candidate, not yet deployed;
see [scope and qualification](docs/technical-design/15-team-organizations.md).
No general-purpose business permission engine is included.

- [数据概览、封禁、申诉和在线会话检查](docs/operations.md)
- [团队管理、项目准入、邀请和退出](docs/team-access.md)
- [Go BFF sign-in example](docs/oidc-consumers.md#go-bff)

This is a **fresh Authova monorepo**. It preserves the three
source workspaces including their uncommitted query API, SDK, CLI, MCP and Skill.
Core and Console run on Kratos; management/query operations use generated
Proto bindings, ordinary repositories use Ent mappings, and reviewed dual-dialect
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
| `internal/migrations/sql` | reviewed PostgreSQL/MySQL migrations, RLS and Atlas sums |
| `docs/migration` | provenance, decisions, compatibility and acceptance status |

Requires Go 1.27.5; `make build-all` builds all three Go executables from this
checkout alone. `npm --prefix console/web ci && npm --prefix console/web run build`
builds the frontend. Core: `bin/authova serve`; Worker: `bin/authova worker`;
Console: `bin/authova-console`. Each needs its own explicit runtime configuration.
Console communicates only through Core HTTP API and has no Core database/master key.

New server deployments default to **MySQL 8.4/InnoDB**; PostgreSQL remains an explicit compatibility option, with no fallback or in-place engine/data conversion. Start with [independent MySQL test setup](docs/local-test.md) and [database policy mapping](docs/mysql-first.md).

Historical local migration instance: [isolated run instructions](docs/migration/RUN.md),
[implementation decisions and capability matrix](docs/migration/IMPLEMENTATION.md),
and [current validation report](docs/migration/VALIDATION.md).
The [previous Core README](docs/migration/LEGACY-CORE-README.md) is retained as
historical documentation; its old deployment commands and performance claims are
not acceptance evidence for this repository.

Production deployment and business-data migration remain separate work. Existing
issuers, identities and keys are outside this repository migration.

Schema engineering: [Ent → Atlas review planning](docs/migration/SCHEMA-PLANNING.md), including compound constraints, protected-object fingerprints and dual-dialect upgrade rehearsals.

The v1 baseline (`001_initial.sql`) remains unchanged. This branch adds the
**v2 candidate** `002_organizations.sql`; its dual-dialect runtime/upgrade qualification
is pending. Old v1 binaries refuse a v2 database; this is not a same-schema rollout. [Versioning and prior test instances](docs/migration/VERSIONING.md).

Error handling: [organization v1.0.1 mappings and exceptions](docs/go-error-handling.md), [validation](docs/go-errors-validation.md).
