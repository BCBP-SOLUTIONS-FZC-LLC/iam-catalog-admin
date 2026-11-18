# Key Design Decisions

The LLD's decision register (§16, CAT-D1 through CAT-D15) is the authoritative record; the
highlights most relevant to day-to-day work:

1. **`departments` + `plans` extracted as one combined service (CAT-D1)** — both share the
   identical "global, no-RLS, operator-write-only, mesh-readable" shape and have no relationship
   to each other's write path; splitting further would multiply deployment overhead with no
   isolation benefit.

2. **This service owns the plan *baseline* only, never the per-tenant override (CAT-D2).**
   `tenants.feature_flags` (the override delta) stays in Core; the effective-value merge happens
   exclusively in Core at I-8 read time. Do not add a merge here even if it looks convenient.

3. **Nullable `workflow_template_limit`/`tender_limit`, `NULL = unlimited` (CAT-D6)** — not a `-1`
   sentinel. `domain.PlanPatch` uses a **double pointer** (`**int`) for both fields specifically to
   distinguish "field absent from the PATCH body" from "field explicitly set to `null`" from
   "field set to a value" — see `plan_handler.go`'s `parseLimit`.

4. **CAT-I1/CAT-I2 keep the shared `/api/v1` prefix (CAT-D8)** — the original LLD spec called for
   a prefix-free `/internal/*` namespace, but that was never built, and `iam-org-membership`'s
   already-deployed `CatalogAdminClient` calls `/api/v1/internal/departments`/`.../plans`
   verbatim. The LLD was retroactively corrected to match the shipped, integrated contract rather
   than the other way around. "Mesh-only" is an authorization/network property (`iam-system` role
   + NetworkPolicy), never a URL-namespace property — don't try to "fix" this path.

5. **TTL-only cross-service cache propagation, no push/webhook invalidation (CAT-D3/CAT-D7)** —
   continues the existing `om:plans` precedent rather than introducing new coupling (this service
   would otherwise need to know its consumers' identities and invalidation endpoints). Deferred,
   not rejected — revisit only if the ~10-minute worst-case propagation window proves operationally
   painful in practice. *Follow-up (Gap-12):* department writes (CAT-1/CAT-2) now also publish a
   best-effort `DepartmentCatalogChanged` SNS hint when `CATALOG_SNS_TOPIC_ARN` is set, so
   subscribed consumers clear `om:departments`/`gm:departments` at once; TTL stays the correctness
   backstop, and plans remain TTL-only.

6. **All error responses are RFC 9457 `application/problem+json` (CAT-D9 updated).** Every handler
   error goes through `domainToProblem` (`internal/adapter/inbound/http/errors.go`) → registered
   `*problem.Type` → `gincommon.AbortWithProblem`. The `errorCode` field carries the
   `UPPER_SNAKE_CASE` sentinel name; `type` is a stable URI per registered type. Do not create new
   custom error DTOs or call `c.JSON` with an error body — always add a new `problem.MustType` entry
   to `errors.go` and a new mapping branch in `domainToProblem`.

7. **`/readyz` fails on a Valkey-only outage despite the cache being "advisory" (CAT-D11).**
   "Advisory" is true per-request (a miss/DEL failure falls through to Postgres with no wrong
   answer); it is *not* true for a sustained outage at the service level — without failing
   readiness, every request would silently fall through to Postgres for the outage's duration,
   amplifying DB load with no external signal. This is intentional; do not "fix" `readyz` to
   ignore cache health without re-reading CAT-D11's trade-off first.

8. **`x-tenant-id` stays required on every route even though nothing reads it afterward
   (CAT-D12).** Every other IAM service requires the same gateway-injected header set, and the
   gateway injects `x-tenant-id` uniformly regardless of backend — carving out a per-service
   exception was judged more coupling risk than the cost of one unused, harmlessly-logged header.

9. **No local audit store (CAT-D10); CAT-1/2/5 are audited in Audit Log via AL-5 (CAT-D14).** A
   local stand-in `audit_log` table was briefly built and then removed, back when no Audit Log
   ingest contract existed — that rejection still stands. Now that AL-5 is specified, each write's
   repository transaction enqueues its entry into `pending_audit_entries` and `platform-audit`'s
   `auditoutbox.Runner` delivers it. Don't reintroduce a hand-rolled AL-5 client or drain loop —
   delivery semantics (lease, backoff, parking, skew) belong to the library. That table is a **delivery buffer, not an audit store**: rows are deleted on
   delivery, and Audit Log is the system of record. Don't turn it into a queryable local audit
   table, and don't call AL-5 on the request path — a down Audit Log must never fail or slow a
   write. Don't drop `updated_at` from `domain.AuditKey` either (v1.42): with `record_version`
   alone, a database restore to an older backup would make a later edit reuse a key Audit Log
   already holds, and AL-5 would silently drop it as a replay.

10. **Single DB role, no migrator/app split (LLD §9).** Unlike every RLS-scoped sibling service,
    `catalog_admin_app` runs both migrations and app traffic — there's no cross-tenant data to
    read around, so the usual migrator/app isolation buys nothing here.

11. **Catalog owns `plans.audit_query_window_days` (CAT-D15).** HLD §6.6's per-tier audit log
    query window (365/1095/2555 days), a plain `int NOT NULL CHECK (> 0)`, editable via CAT-5 and
    served on CAT-4/CAT-I2 for the Audit Log Service to enforce. It gates querying only, never
    retention — don't reuse it as a retention setting.

12. **CHECK-violation matching via `pgcommon.IsCheckViolation`/`ConstraintName`, never a message
    substring search.** `prevent_system_department_name_change`'s trigger (which can't be a real
    CHECK constraint, since it compares `OLD` vs `NEW`) raises with a structured SQLSTATE +
    synthetic constraint name so the Go side can match it the same way it matches a real CHECK
    constraint.

# Extending the Service

- **New department/plan field:** Add column via a new migration (`internal/adapter/outbound/postgres/migrations/`)
  → domain entity (`internal/core/domain/{department,plan}.go`) → repository scan/insert/update
  SQL → DTO (`internal/adapter/inbound/http/dto.go`) → handler mapping function
  (`departmentToResponse`/`planToResponse`) → swaggo annotations → `make swag` → tests at every
  layer. If the field is mutable, add it to the audit diff too (`DepartmentUpdatedAudit`/
  `PlanUpdatedAudit` in `internal/core/domain/audit.go` list their fields explicitly), or its
  changes won't reach the audit trail. A new field on a CAT-I1/CAT-I2 response is safe for Core,
  whose `catalogadmin` client decodes without `DisallowUnknownFields` (that's how
  `audit_query_window_days` shipped). Update the "Data ownership" table in the LLD (§4.7) if the new
  field changes an ownership boundary.
- **New endpoint:** Add the route in `router.go`'s `registerAPIRoutes` (pick the right group —
  public `v1`, `op` for `platform_operator`, `internal` for `iam-system`) → handler method → service
  method → repository method. Give it a `CAT-` ID and add it to the LLD's endpoint catalogue (§5.3)
  and this repo's `README.md` API table — this service's numbering convention (CAT-1..CAT-I2) is
  deliberately its own, not the legacy `O-` numbering from the source LLD (CAT-D5).
- **New domain error / error code:** Add a sentinel to `internal/core/domain/errors.go`, register
  a domain `*problem.Type` via `problem.MustType` in `internal/adapter/inbound/http/errors.go`, add
  a mapping branch to `domainToProblem` in the same file, and add a row to the LLD's error taxonomy
  appendix (§17) and this doc's error-code table below — that table's own history shows it has
  drifted from the real code before (missing `duplicate_code`, then six more codes) and been caught
  only by a deliberate reconciliation pass; don't let it drift again.
- **New CHECK constraint that can't actually be a CHECK** (compares `OLD` vs `NEW`, like
  `chk_system_department_name_immutable`): write it as a `BEFORE UPDATE OF <col>` trigger that
  `RAISE EXCEPTION USING ERRCODE = 'check_violation', CONSTRAINT = '<synthetic_name>', ...` — never
  a bare `RAISE EXCEPTION 'message'` — so `pgcommon.IsCheckViolation`/`ConstraintName` can match it
  structurally on the Go side (see `prevent_system_department_name_change`'s own comment in
  `000001_init_schema.up.sql` for the full reasoning).
- **New cache key:** Add the constant to `internal/adapter/outbound/valkey/cache.go` (mirror
  `DepartmentsKey`/`PlansKey`), read-through in the relevant service method, invalidate
  post-commit in the write path, and add a row to `CACHE_DESIGN.md`'s table and
  [api-and-events.md](api-and-events.md#caching).
- **New business metric:** Add to `internal/adapter/outbound/metrics/metrics.go`: the `var`, its
  construction in `build()` with gincommon's constructor wrapped in `must(...)`
  (`gincommon.NewCounterVec`/`NewGaugeVec`/`NewGauge`/`NewHistogramVec` — never `prometheus.New*`,
  which `validate_metrics.py` rejects), a nil-safe recording helper, and pre-initialized label
  values in `registerOnto`. Record a sample in `exerciseEveryCollector` (`standard_test.go`), run
  `make metrics-inventory` and commit `docs/observability/metric-registry.md`, and document it in
  [operations.md](operations.md#metrics). If it backs a new alert, add a heading to
  `docs/observability/runbooks.md` and run `.github/scripts/check-alert-runbooks.py --write`.
- **New consumer of CAT-I1/CAT-I2:** add its pod labels to `networkPolicy.internalCallers` in
  `deploy/helm/values.yaml` (the API port is closed to every other pod), and have it call as
  `x-user-id: iam-system` with the `iam-system` role. A caller **outside IAM** that needs only
  CAT-I2 goes in `planReaders` instead (namespace, pod labels, ServiceAccount): it gets a
  NetworkPolicy rule plus, when the Istio AuthorizationPolicy renders, a rule limited to
  `GET /api/v1/internal/plans` — the mesh is what confines it, since `iam-system` is admitted on
  every internal route.
- **Changing `DepartmentCatalogChanged` or adding an event:** edit `api/asyncapi.yaml` first.
  - Run `make extract-schemas` and commit the regenerated `internal/adapter/outbound/events/schemas/*.json`; CI's `extract --check` fails on drift.
  - For a new event, also add it to `schemaFiles` in `events/schemas.go` and `name_for` in `.github/scripts/stage-produced-event-schemas.sh`, and give it an HLD §9.4 catalogue entry (CAT-EVT-5).
  - Keep schemas OPEN and changes additive; a breaking change needs a new event/schema name.
  - After `schema-registry.yml` registers the new definition, `make schema-verify` must pass before deploy, or the pod fails startup on the Glue lookup.

# Development Workflow

1. **New feature:** Write a failing test in `test/unit/` (or a white-box test alongside the
   package it exercises, e.g. `internal/core/service/*_extended_test.go`) → implement in the
   service → wire in the handler → update swaggo annotations → `make swag` → `make test-postgres`
   if the change touches a migration or a DB-trigger interaction → `make test-e2e` for a
   full-stack check, and `make build && make test-e2e-binary` (with `make docker-up`) when the
   change touches `main.go`, env handling or wiring.
2. **DB schema/trigger change:** Write the migration SQL (`.up.sql` + `.down.sql`) → run
   `make test-postgres` → verify constraint/trigger tests in `test/postgres/constraints_test.go`.
3. **Cache invalidation change:** Update both the cache-writer (service method, post-write) and
   any TTL constant → check `CACHE_DESIGN.md` and cache tests in
   `internal/adapter/outbound/valkey/cache_test.go`.
4. **Endpoint change:** Update swaggo annotations in the handler first → `make swag` → `make
   swag-check` to confirm no drift → implement + tests → keep the response shape backwards
   compatible or mint a new `/api/v2` path (none exists yet).
5. **Any contract-level change (new field, new error code, new endpoint):** Update the LLD
   (`docs/lld/iam-lld-catalog-admin-config-service.md`) in the same change — this repo's history
   (CAT-D8, CAT-D9, the CHANGELOG's "LLD-vs-code audit" entries) shows the LLD and code have
   drifted from each other more than once; each time, a dedicated audit pass found and fixed it.
   Treat the LLD as living documentation that must track the code, not a one-time artifact.
6. **Before opening a PR:** `make ci` (tidy + fmt-check + vet + lint + arch-lint +
   validate-metrics + metrics-lint + test-ci + build) locally. On a machine where other suites
   are loading Docker the e2e tier can exceed its 7-minute timeout; run it alone with a longer
   `-timeout` to confirm, rather than raising the Makefile limit
   mirrors what `validate-quality.yml`/`validate-test.yml` run in CI, including the ≥98% coverage
   gate and the `go-arch-lint` architecture check.

# Troubleshooting

**`make docker-up` Postgres exits: "data directory was initialized by PostgreSQL version 16, which
is not compatible with this version 17":** the `catalog_admin_pg` volume predates the compose
file's move to `postgres:17-alpine`. `docker compose down -v` (or `docker volume rm
iam-catalog-admin_catalog_admin_pg`) recreates it — this deletes local dev data. `make
test-e2e-binary` can instead be pointed at any Postgres 17 via `E2E_PG_ADMIN_URL`.

**Optimistic lock conflict (409) on CAT-2/CAT-5:** Concurrent edit detected — the client must
re-read the current `record_version` (returned in the `409` body) and retry.

**System department can't be retired / renamed (422):** Working as designed (D-7/D-9/D-11) — an
`is_system=true` department can never have `is_active` set to `false` or its `name` changed
through the API. There is no bypass; changing this requires an operator migration.

**`405` on `DELETE /operator/departments/:id`:** Working as designed (CAT-3, D-4/OP-3) — no
department is ever hard-deletable, `is_system` or not. Retire via `PATCH .../:id`
`{"is_active": false}` instead.

**`CATALOG_TTL_SECONDS` seems ignored / cache TTL looks like 60s regardless of config:** Check the
startup log for a `"invalid CATALOG_TTL_SECONDS, falling back to 60s default"` warning — a
malformed value (non-integer, or `WithCacheTTL`'s own `d <= 0` guard) silently falls back rather
than crashing, since cache TTL misconfiguration is low-stakes. Fix the env var and restart.

**`IAMCatalogAdminAuditDeliveryStalled` / audit entries not reaching Audit Log:** Check the
startup log — `"audit-entry delivery disabled: AUDIT_LOG_BASE_URL unset"` means the Runner has no
client (entries are safe; they accumulate until the URL is set, and
`iam_catalog_admin_audit_delivery_enabled` reads `0`). Otherwise read `last_outcome`/`last_error`
on the pending rows: `retry` = Audit Log unreachable or erroring
(`iam_catalog_admin_audit_delivery_total{outcome="error"}`; check the NetworkPolicy egress,
`networkPolicy.auditLogEgress`); `not_admitted` = `401`/`403`, usually a mesh-principal mismatch
(the Helm `serviceAccount.name` must be `iam-catalog-admin`); `skew` = Audit Log doesn't know the
entry type yet (Audit Log older than v0.2.0 for `config.plan.trial_profile.updated`). If the pod panics at
startup on an `AUDIT_*` value, it is `platform-audit`'s `config.FromLookup` validation
(`AUDIT_SOURCE_SERVICE` must be `iam-catalog-admin`; `AUDIT_DELIVERY_INTERVAL` 1s–1m,
`AUDIT_LOG_TIMEOUT` 1s–25s). For `IAMCatalogAdminAuditEntriesRejected`, read `last_error` on the
`status = 'failed'` rows, fix the cause, then requeue them with `catalog-admin-config audit-admin requeue` (or
`discard`/`resolve` if they won't be sent) — the idempotency key is unchanged, so Audit Log
deduplicates the replay.

**Cross-tenant / stale department or plan data visible in Core or Group Mapping Service:**
Not a bug in this service by itself — check whether it's within the documented TTL propagation
window first (up to 600 s normally, up to 24 h under the consumer's stale-if-error fallback,
CAT-D3/CAT-D7). If it's been longer than that, the problem is on the **consumer** side (`om:*`/
`gm:*` cache population or TTL config in Core/Group Mapping), not here — this service has no
push/webhook invalidation to debug.

**Migration fails with an advisory-lock error:** Confirm `MIGRATION_DATABASE_URL` (or the fallback
DSN) bypasses PgBouncer — `pg_advisory_lock` is session-scoped and breaks under transaction
pooling. If `PG_BOUNCER_MODE=true` and `MIGRATION_DATABASE_URL` is unset, `main.go` should have
already refused to start (`validateRequiredEnv`); if it didn't, that's the actual bug to chase.

**`go-arch-lint` fails in CI:** Check which component's `mayDependOn` list in `.go-arch-lint.yml`
you've violated — most commonly, something under `internal/core/` importing an `adapter/` package
directly, or `internal/core/domain` picking up a dependency on anything at all. `deepScan: false`
means only import-level violations are caught, not DI wiring through `main.go`.

**Coverage gate (≥98%) fails in CI:** Run `make cover-func` locally to see the per-function
breakdown; `.coverage/{unit,postgres,integration,e2e}.out` are merged via `scripts/merge_coverage.py`
(max-count strategy) into `coverage.out`, so a branch only exercised by `test/postgres` (e.g. a
trigger-raised CHECK violation) won't show as covered from `test/unit` alone — run the full
`make test-ci` before concluding a branch is truly uncovered.

**A new `test/postgres`/`test/e2e` test runs slower than its siblings, or `make test-ci` regresses
back toward its pre-parallelization time:** Check the new test calls `t.Parallel()` as its first
statement (after `t.Helper()` if it has one) — every existing test in both packages does, and each
already builds its own isolated Postgres container/pool (e2e also its own `miniredis` +
`httptest.Server`), so there's no shared state that would make parallel execution unsafe. A test
missing `t.Parallel()` still passes, it just runs serially against the others — a silent wall-time
regression, not a test failure, so it won't surface as a CI red X.

---

# Appendix — Error Codes

Every error response is an RFC 9457 `application/problem+json` body. The `errorCode` field
(UPPER_SNAKE_CASE) is the primary discriminator for clients; `type` is a stable URI per registered
`*problem.Type`. Mapping lives in `domainToProblem` (`internal/adapter/inbound/http/errors.go`) —
any error not covered there falls through to 500 internal-error (detail redacted).
See [api-and-events.md](api-and-events.md) for the full response shape.

| `errorCode` | HTTP | Extra field(s) | Meaning |
|---|---|---|---|
| `VALIDATION_ERROR` | 400 | `validationErrors[].field` when one field is at fault | A request body fails a field-level check — malformed JSON, missing `code`/`name` (CAT-1), a `code` outside `^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`, a whitespace-only `name`/`display_name` or one over 200 characters or with control characters, a Postgres data exception (SQLSTATE class `22`, e.g. a NUL byte), negative limit/trial-days, `audit_query_window_days` < 1, unrecognized `custom_branding`, or `record_version=0` on a PATCH. |
| `UNSUPPORTED_MEDIA_TYPE` | 415 | — | A POST/PUT/PATCH `Content-Type` isn't `application/json` (`RequireJSONContentType`). |
| `PAYLOAD_TOO_LARGE` | 413 | — | Request body exceeds the 1 MB cap (`Content-Length` pre-check or `http.MaxBytesReader`). |
| `NO_MUTABLE_FIELD` | 400 | — | CAT-2 body has neither `name` nor `is_active`; or CAT-5 body has no mutable field set at all. |
| `INVALID_FEATURE_VALUE` | 400 | — | CAT-5's `feature_set` contains a non-scalar value (nested object/array barred). |
| `MISSING_IDENTITY_HEADERS` | 401 | — | `x-user-id`/`x-tenant-id` absent or not a valid UUID (`IdentityBridgeMiddleware`), or a defense-in-depth re-check finds no identity context at all. |
| `INSUFFICIENT_ROLE` | 403 | — | Caller lacks the role a route requires — `platform_operator` for CAT-1–5, `iam-system` for CAT-I1/CAT-I2 (iam-system only), or `iam-system`/`commercial-system` for CAT-I2 — or calls an operator route as a service identity (`iam-system`/`commercial-system`), which is for the internal reads only. |
| `DEPARTMENT_NOT_FOUND` | 404 | — | No `departments` row for the given ID (CAT-2, CAT-7). |
| `PLAN_NOT_FOUND` | 404 | — | No `plans` row for the given tier code (CAT-4, CAT-5), including an unrecognized code. |
| `FIELD_IMMUTABLE` | 422 | `validationErrors[].field` (`"code"` or `"is_system"`) | CAT-2 body includes `code` or `is_system` (D-2/D-10, D-7/D-11). |
| `SYSTEM_DEPARTMENT_CANNOT_BE_RETIRED` | 422 | — | CAT-2 attempted to set `is_active=false` on an `is_system=true` department (D-7, D-9/D-11). |
| `SYSTEM_NAME_IMMUTABLE` | 422 | — | CAT-2 attempted a `name` change on an `is_system=true` department (D-11). |
| `OPTIMISTIC_LOCK_CONFLICT` | 409 | `detail` includes current `record_version` | CAT-2/CAT-5's `record_version` didn't match the current row. |
| `CONFLICT` | 409 | — | CAT-1's `code` already exists (unique violation on `uq_departments_code`, D-10). |
| `DB_UNAVAILABLE` | 503 | — | A raw Postgres error whose SQLSTATE class (`08`/`53`/`57`/`58`) or code (`57014` statement timeout, `55P03` lock timeout) indicates connectivity, resource exhaustion or a timeout (`pgstate.IsUnavailable`). |
| `DEPENDENCY_UNAVAILABLE` | 503 | — | A DB error that isn't a recognized SQL-protocol error, `DomainError`, `pgx.ErrNoRows`, or a context cancellation — catch-all for transport failures. |
| `CACHE_UNAVAILABLE` | 503 | — | Mapped but **never emitted** — cache failures are advisory and fall through to Postgres silently (CAT-FAIL-1). |
| `METHOD_NOT_ALLOWED` | 405 | — | `DELETE /operator/departments/:id` (CAT-3), or any route hit with a disallowed HTTP verb (the router's `NoMethod` handler). |
| `INTERNAL_ERROR` | 500 | — | Unclassified failure; detail is **never** sent to the client. Includes `GET /asyncapi` failing to parse the embedded spec. |
| `catalog_unavailable` | 503 | — | Emitted by a **consumer** (Core, Group Mapping), **never by this service** — the downstream consequence of this service being unavailable while a consumer's cache is also empty. |

---

**LLD version:** v1.59 (`docs/lld/iam-lld-catalog-admin-config-service.md`) — check its revision
history table before assuming any section number or claim above is still current; this service's
own history shows the LLD gets corrected via dedicated audit passes fairly often.
