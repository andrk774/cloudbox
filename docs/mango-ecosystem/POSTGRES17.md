# PostgreSQL 16 to 17 migration rehearsal and runbook

## Isolated evidence (2026-11-29)

Disposable Docker containers cloudbox-mango-audit-pg16 and cloudbox-mango-audit-pg17 were used; no production volumes or application databases were touched. PG16 had migrations 001–007 and a fixture user, file node and session. pg_dump -Fc was restored with pg_restore --exit-on-error into a separate cloudbox_restore database on PostgreSQL 17.11. Then cloudbox migrate applied migration 008; schema_migrations count became 8.

Canonical row JSON checksums before/after restore (count=1 each):

| Table | MD5 aggregate |
|---|---|
| users | aeb5249f3affb3ed8286e93ad1eebdb1 |
| nodes | 3d7a96b6cc41de80c410bd2d0a2dd715 |
| sessions | 7a8f930ebee23440b73d552335df001d |

Dump SHA256: C1A7EDB8ECCBD746CFD4B5F4CC03F07D8814A0BACF9A7C80A0E4084537481642.

Rollback rehearsal re-read the untouched PG16 fixture after migration: all three original checksums remained identical. Runtime role SELECT succeeded; CREATE TABLE failed with permission denied for schema public. This is a small logical-restore rehearsal, not proof for the entire production dataset or a production traffic cutover. Blob payload migration was not exercised by this fixture.

## Production procedure

1. Inventory source version, database size, extensions, roles, sequences, migration names and blob storage paths. Record per-table counts and ordered row checksums; record SHA256 of blob files separately. Estimate downtime with a restored production-sized copy.
2. Stop all writers, workers and scheduled jobs. Back up database with `pg_dump -Fc -f cloudbox.dump "$SOURCE_DATABASE_URL"` using a compatible client; this creates a logical custom-format backup. Back up role grants with `pg_dumpall --globals-only` and protect that file because it may contain password hashes. Back up blob storage and CB_SECRET separately. Never mount a PostgreSQL 16 data directory in PostgreSQL 17.
3. Provision a new PostgreSQL 17 volume and database. Restore into an empty database with `pg_restore --exit-on-error --no-owner --dbname="$TARGET_MIGRATION_URL" cloudbox.dump`. Explicitly establish the desired object owner. Verify counts, checksums, constraints, sequences and blob references before accepting the restore.
4. Run `cloudbox migrate` with CB_DATABASE_URL set to migration credentials. It applies pending SQL migrations under an advisory lock. Validate all eight migration records and perform upload/download/share/version/session smoke tests.
5. Grant runtime CONNECT, schema USAGE, table SELECT/INSERT/UPDATE/DELETE and sequence USAGE/SELECT. Do not grant schema CREATE or ownership. Configure ALTER DEFAULT PRIVILEGES for the actual migration owner so future tables receive runtime DML grants. Keep migration credentials out of the runtime container. Set CB_MIGRATE_ON_START=false.
6. Switch only CloudBox's connection string and start writers. Keep the old volume and backups intact. Monitor errors and data integrity before deleting anything.
7. Roll back before any new writes by stopping the new service and restoring its prior connection string/image. After new writes, rollback requires reconciliation or restoring a newer logical backup; blindly switching to the old database loses those writes. Never assume a PostgreSQL major-version downgrade of the data directory is supported.

Use pg_isready for availability, SELECT version() for the running engine, and a representative application request to distinguish database health from application readiness. Existing compose defaults were deliberately not switched against live volumes. Deploy the new major version only after the above staged migration.
