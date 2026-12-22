> Historical records below describe earlier catalogs. For the current MySQL
> v8 catalog (next migration 009), follow [operations](../operations.md)
> and [schema planning](SCHEMA-PLANNING.md). Do not run the proposed-v2 script
> against this catalog.

# Organization schema-v2 candidate (2026-11-28)

This branch adds `002_organizations.sql` in both dialects. It does not alter
`001_initial.sql`, rewrite history or mutate any running database. Organization,
member, client-admission and immutable token-version bindings have separate
physical identities. Three App-scoped tables add FORCE RLS; the organization
metadata table, like apps, remains platform metadata. The runtime requires a clean
v2 catalog; old v1 binaries cannot start against v2.

The implementation is not yet dual-dialect/upgrade qualified. Physical extensions
are authored from the new DDL; Atlas inspection/diff of both actual fixture DBs
must verify their constraint-expression normalization and complete graph. Do not
publish based on static metadata or `go test` compile-only results.

A release must rehearse actual v1 data -> v2 migration plus repeat migration,
issuer/key/user/session continuity, and recovery without losing subsequent data.
The existing same-schema old-image rollback cannot serve as that proof. No down
migration/drop is authorized as an automatic recovery. A compatibility bridge
release or separately reviewed backup/recovery strategy is required before formal
promotion. The legacy `upgrade-gates.py` below is a historical proposed-v2 demo;
it is not an executor for this real 002 and must not be run against a live fixture.

The following v1 record is historical and unchanged:

# Database versions: current unpublished v1

User authorization on 2026-11-08 permits consolidating the four delivery diagnostic
columns into PG/MySQL `001_initial.sql` before first release. Current catalog and
compiled schema version are **1**, with no product 002. Ent types are unchanged;
Atlas checksums are regenerated. Next reviewed migration is 002. Frozen Go error
standard v1.0.1 is unchanged; this is an explicit pre-release migration exception.

Existing Lab v1 databases retain their earlier checksum. Current binaries reject
that mismatch; no instance was rebuilt, migrated or renumbered. A separately
reviewed instance/data plan is required before any switch. The temporary v2
implementation and its upgrade evidence remain in Git c014110 and
[historical error acceptance](../go-errors-v2-historical.md), not current proof.

The former **v8** meant the source database's eighth schema migration. It was
not an Authova product release number. Because this repository is unpublished,
its complete current structure is consolidated into one reviewed initial
migration per dialect: `internal/migrations/sql/{postgres,mysql}/001_initial.sql`.
At consolidation the compiled database schema version was **1**. The public API was already
`/api/v1` and stays there. Product/package build labels and encrypted payload
format versions are separate version domains and are not renumbered here.

The baseline directly creates all 30 product tables, final column/default
values, 39 foreign keys, compound identities, checks, special indexes and the 24
PostgreSQL FORCE RLS policies. It does not run the source project's eight-step
history or its data backfills. Encryption, AAD, legacy gob readers and persisted
payload formats remain unchanged. The Ent-to-Atlas model has zero diff on fresh
PostgreSQL and MySQL v1 databases.

The next reviewed change uses `002_<name>.sql` from `schema-plan`.
Later migrations continue 003, 004, etc.; runtime and migrator
both read the same checksum-validated contiguous catalog. There is no hardcoded
version-eight startup list or special version-two legacy backfill branch.

## Existing data is not renumbered

Never update `authova_schema.version` to pretend an old database is v1. The new
binary rejects a newer database version, a different baseline checksum, dirty
history and an unversioned nonempty application schema. Applying v1 is an empty
schema initialization, not an implicit source-data migration. Any business-data,
identity, issuer or key migration remains a separate explicitly planned task.

The previous isolated test databases (`authova` and
`authova_migration_agent_demo` in the new migration Compose project) and their
private keys remain preserved. The original three source repositories and their
services/databases/keys are untouched. New local instances use:

| Purpose | Database | Private local state |
| --- | --- | --- |
| Core / Worker / Console | `authova_v1` | `.migration/instance-v1` |
| Agent example | `authova_migration_agent_v1` | `.migration/demos/v1/agent` |
| Passkey example (on demand) | `authova_migration_passkey_v1` | `.migration/demos/v1/passkey` |

Core and Console retain the localhost ports 38080/38090. The Agent example
retains 38288 (Core 38280 and Console 38290). New databases have independent new
keys/operators/Apps; prior demonstration users are not silently imported.

## Evidence and historical references

`v1-validation.json` records acceptance of the consolidated baseline. Earlier
validation/performance reports may mention schema 8; those are preserved as
historical evidence and are not relabeled as v1 test results. Source manifests
and historical design documents likewise retain their actual source versions.
Current instructions use schema v1, with the next candidate numbered 002.

The bounded old/new benchmark uses two fresh databases, each initialized by its
own binary. Only newly seeded synthetic product facts are copied by column name;
version histories are never copied or edited. This permits a source-schema-8
binary and a new-baseline-1 binary to be compared without faking compatibility.


A genuine next-version rehearsal is reproducible with
`python3 scripts/migration/upgrade-gates.py --evidence .migration/v1-upgrade-new`.
It builds a proposed v2 binary in a private source copy, initializes disposable
v1 databases with the current binary, applies and reruns v2 through the real
locked migrator, checks both revision ledgers, starts the upgraded HTTP server
under DML-only credentials and confirms the v1 binary refuses the v2 DB. It
removes only its created databases and leaves the product catalog at v1.
