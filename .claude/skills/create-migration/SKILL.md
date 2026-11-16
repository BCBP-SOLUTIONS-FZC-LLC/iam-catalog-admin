---
name: create-migration
description: Scaffold a new Postgres migration for iam-catalog-admin and run schema-gov + swag drift checks
disable-model-invocation: true
---

Scaffold the next migration file in sequence:

1. List files in `internal/adapter/outbound/postgres/migrations/` to find the highest `NNNNNN` prefix and increment by 1 (zero-padded to 6 digits).
2. Create `internal/adapter/outbound/postgres/migrations/NNNNNN_<args>.sql` with the stubs:
   ```sql
   -- migrate:up

   -- migrate:down
   ```
3. Run `make schema-check` — fail loudly if it exits non-zero (asyncapi/schema-gov drift gate).
4. Run `make swag-check` — fail loudly if it exits non-zero (Swagger drift gate).
5. Remind the user:
   - Fill in the `-- migrate:up` and `-- migrate:down` SQL bodies.
   - Run `make schema-validate` before merging if any new columns affect the event schema.
   - Run `make metrics-inventory` if the migration adds or renames tables that appear in business metrics.
   - All four test tiers (`make test-ci`) must stay green — the 98% coverage gate applies.
