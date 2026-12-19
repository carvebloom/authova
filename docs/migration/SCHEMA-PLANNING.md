# Ent → Atlas OSS migration planning

The planning gap is implemented by `cmd/schema-plan` and `internal/schemaplan`.
The official path combines generated Ent field/index metadata with an explicit
physical extension. Direct `ent.Client.Schema.Create` or an unextended
`internal/ent/migrate.Tables` diff remains unsupported and is never used by
production. The extension deliberately keeps ORM entity identity separate from
physical App-bound identity, without changing runtime repository transactions.

## Model ownership

- `internal/ent/schema/*.go` owns every ordinary column's type, size, nullability,
  dialect-specific SQL default and shared index. Defaults are SQL annotations,
  not newly assigned application default values. The pinned Ent generator emits
  `internal/ent/migrate/schema.go`. Its local Apache-licensed template override
  fixes quoting of JSON/string expression defaults; generation is reproducible.
- `internal/schemaplan/model/mysql.json` owns physical primary and foreign
  keys, delete/update actions, index aliases, checks and the generated signing-key
  column. The model has 41 product tables and 50 foreign keys at v5.
  Nine SQL-only tables are explicitly allowed in `DesiredFromTables`.
  See [the table inventory](../implementation/FLOWS-AND-DATABASE.md).
- The planner preserves external tables and migration metadata by identity.
  The disposable empty-database gate checks every created table, including the
  three ledgers. It rejects undeclared tables in that fixture. It never deletes
  external tables from a running instance.

## Generate and verify a review

Build with Go 1.27.5 and `make schema-plan`. Load the isolated test database DSN
into `AUTHOVA_PLAN_DATABASE_URL` using a private environment/secret mechanism.
The command takes an environment variable name, never a DSN command argument.
Use a migration owner or a dedicated schema-audit account. It always starts a
read-only repeatable-read transaction, even with an owner credential.

```sh
mkdir -p .migration
bin/schema-plan --dialect mysql --check
bin/schema-plan --dialect mysql --out .migration/review-mysql --name add_field
bin/schema-plan --dialect mysql --verify .migration/review-mysql/review.json
```

Each output directory must be new. A
no-op emits only `review.json`; it does not create an empty migration. A real diff
emits the next numbered SQL candidate (currently `006_<name>.sql`) and a report
with source/target fingerprints, statements, SQL checksum and protected-object
hashes. `--verify` recomputes the plan and checks the SQL artifact; stale source,
changed model, changed protected objects or edited SQL is rejected. The command never applies DDL or advances migration history.

New tables, destructive changes and required columns without defaults need
explicit review. The `--review-destructive` flag only changes what the plan
may include. Review App-bound identities, privileges, retention, uniqueness,
foreign keys and backfill with representative data in an isolated database.

## Protection and versioning

A complete review requires visibility of routines, views and triggers.
Keep SHOW_ROUTINE (global), SHOW VIEW and TRIGGER (schema) on a dedicated
reviewer. Never broaden runtime privileges to make planning succeed.
The report records counts and hashes of visible definitions. Handle changes
to these objects separately from table diffs.

Review the candidate SQL and backfill, add the next contiguous file under
`internal/migrations/sql/mysql`, then run `make migration-hash`. Keep old
checksums immutable. Validate fresh creation, upgrade, dirty-state refusal
and recovery on disposable data. See [operations](../operations.md) for
the guarded upgrade procedure. Never blindly replay an unknown outcome.

## Acceptance gates

- TestEntPhysicalMapping inspects physical tables through the runtime role.
- TestAtlasProposedUpgrade exercises proposed changes on an isolated database.
- TestAtlasPlanningCLI verifies report and SQL consistency and rejects overwrite.
- TestVersionCatalog and TestMaintenanceGates cover catalog and migration state.
- `make schema-plan-test` runs the focused suite. Run the full database profile
  before release. Neither review output nor test success authorizes deployment.
