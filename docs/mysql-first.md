# Authova database contract

Authova runs on MySQL 8.4 with InnoDB. Set AUTHOVA_DATABASE_DRIVER=mysql
and provide a go-sql-driver/mysql DSN. The default is mysql. Other drivers
and PostgreSQL URLs fail closed. Never relabel, reuse or convert old state.

## Runtime and migration

- Give Core and Worker a restricted runtime identity with direct SELECT,
  INSERT, UPDATE and DELETE on the application database only. No active roles,
  global grants, DDL or grant option. Console receives no DB credentials.
- Use a separate migrator for the reviewed MySQL catalog. Preserve utf8mb4_bin,
  version order, dirty checks, Atlas revisions and the checksums of 001 and 002.
  Use verified TLS for non-local deployments.
- Use a new private state directory and unique Compose project for local testing.
  The configuration must record LOCAL_TEST_DATABASE_DRIVER=mysql.
  See [independent setup](local-test.md).

MySQL has **no RLS**. App-scoped repositories enforce App predicates; compound
unique keys/foreign keys and real cross-App tests supplement that boundary.
MySQL outbox uses the existing dispatch-row-before-message lock order, SKIP
LOCKED, attempt fencing and App budgets. At-least-once delivery, unknown send/ack
facts, and prohibition on replaying uncertain business commits remain unchanged.
DDL implicit commit is not treated as rollback-capable DML: the reviewed migrator
and dirty/checksum ledgers remain the only schema owner.

## Verification

Run make test-integration TEST_DATABASE_DIALECT=mysql against an owned
disposable schema with Valkey and a fresh key, followed by
python3 scripts/verify-contract-combination.py. See [TESTING.md](../TESTING.md).
The real Atlas planning CLI now runs on MySQL. No selected tests may skip.
The separate GitHub and Woodpecker jobs use MySQL with Valkey.

The earlier [validation record](mysql-first-validation.json) documents an
older revision. Historical dual-engine reports do not qualify this build.
