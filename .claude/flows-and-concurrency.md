# Key Request Flows

This service makes no cross-service call on the request path (LLD §4 — a leaf there); its one
outbound call, Audit Log AL-5, is made only by `platform-audit`'s background Runner (see "Audit
delivery" below). Every write changes a single business row via `pgcommon.RunInTx` (CAT-FAIL-3); CAT-1/2/5
also row-lock the pre-image (updates only) and enqueue a `pending_audit_entries` row in that same
transaction. Every flow below is a single HTTP request and one DB transaction (plus, for reads,
one optional cache round-trip).

## CAT-1 — Create department (`POST /operator/departments`)

1. `requireOperator` re-check (defense-in-depth on top of `RequireOperatorRole` middleware).
2. `DepartmentService.Create` validates `code`/`name` are non-blank.
3. `DepartmentRepository.Insert` — `INSERT ... RETURNING`, `id` generated client-side
   (`uuid.New()`) if not set. A unique-violation on `uq_departments_code` (via
   `pgcommon.IsUniqueViolation`) maps to `409 conflict` with sub-code `duplicate_code`. In the
   same transaction, `enqueueAudit` (`audit_outbox.go`, through `platform-audit`'s
   `auditoutbox.Enqueuer`) inserts the `config.department.created` audit entry
   (`domain.DepartmentCreatedAudit`) into `pending_audit_entries`.
4. `iam_catalog_admin_writes_total{table="departments",op="insert"}` incremented inside the
   repository's `withPool` callback (the sole recording point — the handler layer no longer
   increments separately, removing the previous double-count).
5. `cat:departments` cache key deleted (post-commit, best-effort). If `cache.Set` fails on a
   subsequent miss re-population, the failure is logged at WARN via the service-layer logger
   injected by `WithLogger(log)` in `main.go` (`port.Logger` interface, `DepartmentService`).
6. `DepartmentService.notify()` calls `port.EventNotifier.NotifyDepartmentChanged` (Gap-12,
   best-effort fire-and-forget). When `CATALOG_SNS_TOPIC_ARN` is set, `SNSEventNotifier` publishes
   a `DepartmentCatalogChanged` platform-events envelope to `iam-catalog-events` via
   `platform-events.Publisher` — a publish error is logged and discarded, never returned to the
   caller. When unset, `NoopEventNotifier` does nothing.

## CAT-2 — Patch department (`PATCH /operator/departments/:id`)

1. `requireOperator` re-check.
2. Raw JSON body is read via `io.ReadAll` (error → `400 validation_error`) **before** DTO binding
   to check for `code`/`is_system` keys — either present returns `422 field_immutable` immediately
   (a request-shape check the DTO struct alone couldn't perform, since it would just silently drop
   unknown-to-it fields). Body is rewound into a `bytes.NewReader` for `ShouldBindJSON`.
3. `DepartmentService.Patch` validates: at least one of `name`/`is_active` provided (else `400
   no_mutable_field`); non-blank `name` if provided; **`record_version >= 1`** (else `400
   validation_error` — a zero value means the client omitted the field; previously this produced
   a misleading `409 optimistic_lock_conflict`).
4. `DepartmentRepository.Update` first reads the pre-image `SELECT ... FOR UPDATE` (no row →
   `404 department_not_found`), then issues `UPDATE ... WHERE id=$1 AND record_version=$2
   RETURNING`, then enqueues the `config.department.updated` entry
   (`domain.DepartmentUpdatedAudit`, `nil` — nothing enqueued — when nothing changed), all in one
   transaction. Three DB-level outcomes are possible on the `UPDATE`:
   - **Success** — row returned, `touch_row()` trigger bumped `record_version`/`updated_at`.
   - **Version conflict or missing row** — `pgx.ErrNoRows`; a follow-up probe
     (`SELECT record_version WHERE id=$1`) disambiguates: no row → `404 department_not_found`; a
     row with a different version → `409 optimistic_lock_conflict` (`record_version` in the body).
   - **CHECK violation from a trigger** — `chk_system_department_active` (retiring a system
     department) or `chk_system_department_name_immutable` (renaming a system department's `name`)
     bubble up as a raw `*pgconn.PgError`. `DepartmentService.Patch` matches these **structurally**
     via `pgcommon.IsCheckViolation(err)` + `pgcommon.ConstraintName(err)` — never a message
     substring search — and maps them to `422 system_department_cannot_be_retired` /
     `422 system_name_immutable{field:"name"}` respectively.
5. On success: `iam_catalog_admin_writes_total{table="departments",op="update"}` incremented
   inside the repository (sole recording point), `cat:departments` invalidated.
6. `DepartmentService.notify()` publishes `DepartmentCatalogChanged` (same as CAT-1 step 6 above —
   fire-and-forget via `platform-events.Publisher`, error discarded).

## CAT-3 — Delete department (`DELETE /operator/departments/:id`)

Always returns `405 method_not_allowed` — `DepartmentService.DeleteBlocked()` is a pure function
with no DB call at all. Unlike some sibling services' *conditional* 422 block (only `is_system`
departments), this service blocks the verb **unconditionally** for every department, so `405` (the
method itself is disallowed) is the correct status, not a 422 domain-rule check. The DB-level
`prevent_department_delete()` trigger is the true last line of defense in case this handler is
ever bypassed.

## CAT-5 — Patch plan (`PATCH /operator/plans/:code`)

1. `requireOperator` re-check.
2. `:code` validated against the `tenant_plan` ENUM values before anything else (`404
   plan_not_found` for an unrecognized tier).
3. Handler-level `parseLimit` (see [api-and-events.md](api-and-events.md)) resolves
   `workflow_template_limit`/`tender_limit`'s three-state `json.RawMessage` into a `**int`.
4. `PlanService.Patch` re-validates every field the DB's own CHECK constraints would reject
   (non-negative limits/trial days, `audit_query_window_days >= 1`, `custom_branding` enum
   membership) so violations surface as
   `400 validation_error` rather than a raw constraint error reaching the client. `feature_set`
   values are validated as scalars only (`400 invalid_feature_value{key}` for a nested
   object/array) — mirrors the same defense Core applies to its own `tenants.feature_flags`
   override delta.
5. `PlanRepository.Update` builds a dynamic `SET` clause from only the non-nil patch fields —
   `UPDATE plans SET ... WHERE code=$1 AND record_version=$2 RETURNING`. Same `FOR UPDATE`
   pre-image read and ErrNoRows-then-probe disambiguation as CAT-2 for `404 plan_not_found` vs.
   `409 optimistic_lock_conflict`, and the same in-transaction enqueue of the
   `config.plan.updated` entry (`domain.PlanUpdatedAudit`, per-key `feature_set.<key>` diff).
   The diff covers every plan column, `audit_query_window_days` included.
6. On success: `iam_catalog_admin_writes_total{table="plans",op="update"}` incremented inside the
   repository (sole recording point, as for CAT-1/CAT-2), `cat:plans` invalidated.

## Audit delivery (background, LLD §7.6.1, CAT-D14)

Not a request flow — nothing on the request path waits on it, so a down or slow Audit Log never
fails or slows a write.

Delivery is `platform-audit` v0.1.1's `auditoutbox.Runner` (outbox mode, iam-adopters §5.2).

1. `newAuditOutbox` (`cmd/catalog-admin-config/audit_delivery.go`) resolves the `AUDIT_*` config
   (`config.FromLookup`; `AUDIT_SOURCE_SERVICE` defaults to and must equal `iam-catalog-admin`),
   calls `audit.InitMetrics`, fails startup if the app role can't insert
   (`auditoutbox.CheckEnqueueAccess`), and builds the `Enqueuer` (injected into both repositories
   via `WithAuditEnqueuer`) and one `Runner` per pod on the app pool (the table has no RLS, so it
   sees every row). With `AUDIT_LOG_BASE_URL` unset the client is nil: delivery is off,
   `iam_catalog_admin_audit_delivery_enabled` is `0`, one startup warning is logged, and rows
   accumulate durably while the backlog gauges keep reporting them (so
   `IAMCatalogAdminAuditDeliveryStalled` still fires).
2. Enqueue (in the write's transaction): key = `domain.AuditKey` (`uuidv5` of
   `table:id:record_version:updated_at`) passed verbatim with `IDFromKey`, so row id =
   `Idempotency-Key` as before the library; `tenant_id` = `audit.PlatformTenantID`, written at
   enqueue. An entry the library rejects is logged, counted and skipped — the write still commits
   (PA-INV-1); any other DB error rolls the write back.
3. Every `AUDIT_DELIVERY_INTERVAL` (5 s) the Runner claims up to `AUDIT_DELIVERY_BATCH_SIZE` (50)
   due rows under a lease (`AUDIT_DELIVERY_CLAIM_LEASE`, default max(1m, `AUDIT_LOG_TIMEOUT` +
   35 s)), so replicas never double-claim, and POSTs each to AL-5 as `iam-system`
   (`x-user-id: …00a1`, `x-tenant-id` = the platform tenant): `201`/`200` → row deleted;
   `429`/`5xx`/transport error → retry with backoff up to `AUDIT_DELIVERY_BACKOFF_MAX` (5m), parked
   `failed` after `AUDIT_DELIVERY_MAX_ATTEMPTS` (50); `422 UNKNOWN_ENTRY_TYPE` (`skew`) and
   `401`/`403` (`not_admitted`) wait without being parked; any other `4xx` → parked `failed`.
   Parked rows are handled with `catalog-admin-config audit-admin` (`auditoutbox.Requeue`/`Discard`/`Resolve`).
4. The Runner's `Observer` (`legacyAuditMetrics`) feeds `iam_catalog_admin_audit_delivery_total{outcome}`
   (`success`/`failure`/`error`; skew and not_admitted count as `error`) and
   `iam_catalog_admin_pending_audit_entries{status}` for the compatibility period, alongside the
   library's own `platform_audit_*` metrics.
5. `/healthz` checks `runner.Alive()` (a stalled loop, never an Audit Log outage; not in `/readyz`).
   At shutdown `runner.Stop` (10–15 s) runs in parallel with the metrics server's shutdown; a cut-off
   delivery is retried later under the same key.

## CAT-6/CAT-7 — Public department reads

- **CAT-6** (`GET /departments`): `DepartmentService.List` reads through `cat:departments`
  (60 s TTL); `?active_only=true` is applied **in-memory after** the cache read, so both the
  filtered and unfiltered views share one cache entry.
- **CAT-7** (`GET /departments/:id`): not cache-fronted — `DepartmentRepository.FindByID`
  straight to Postgres.

## CAT-I1/CAT-I2 — Internal bulk reads (mesh-only)

- **CAT-I1** (`GET /internal/departments`): `requireSystem` re-check, then
  `DepartmentService.List(ctx, activeOnly=false)` — the **same** cache entry and code path CAT-6
  uses, just always unfiltered. Response adds `as_of` (server `time.Now().UTC()` at response-build
  time, not a cache timestamp).
- **CAT-I2** (`GET /internal/plans`): `requireSystem` re-check, then `PlanService.List` — the
  same `cat:plans`-backed path CAT-4's list uses. Response additionally builds a
  `record_versions map[string]int64` alongside the `plans[]` array. Each plan carries
  `audit_query_window_days`, which the Audit Log Service reads (CAT-D15); Core ignores it.

Both are read-only, side-effect-free, idempotent `GET`s over an immutable-until-next-write
snapshot — no ordering, retry, or idempotency-key concern.

# Concurrency & Consistency

## Optimistic concurrency

Both mutable resources (`departments`, `plans`) use `record_version` — a monotonic **counter**,
never a timestamp (timestamps collide under sub-millisecond concurrent writes) — bumped by the
`touch_row()` trigger on every genuine `UPDATE` (guarded by `WHEN (OLD.* IS DISTINCT FROM
NEW.*)`, so a no-op `PATCH` never inflates the version). Every mutable response includes
`record_version` so clients can round-trip it. A conflict returns `409` with the row's *actual*
current version, letting the client retry without a second read.

## Transaction discipline

There is **no `RunInTx`/event-injection seam of the kind `iam-user-profile` has** — every
repository method wraps its own work in its own transaction via `withPool`
(`internal/adapter/outbound/postgres/db.go`, thin wrapper over `pgcommon.RunInTx`). This is
possible because every write in this service changes a single business row (CAT-FAIL-3), and its
only side effect — the audit enqueue — lives inside that same repository call: the CAT-1/2/5
transaction holds the `FOR UPDATE` pre-image read (updates only), the write, and the
`pending_audit_entries` insert. The caller identity reaches the repository as a
`domain.AuditRequest` on the context (`IdentityBridgeMiddleware` → `port.WithAuditRequest`), so no
repository port or service signature changed and no wider transaction boundary is needed.

## Cache consistency

Cache invalidation (`DELETE cat:<table>`) always runs **after** the DB write commits
successfully, never before or interleaved with it — a pre-commit `DELETE` would race a concurrent
reader into repopulating the cache with the stale pre-write value. It is a **delayed double delete**
(`invalidateCatalogKey`, `internal/core/service/cache_invalidation.go`): once right after the commit
and again 2 s later, both detached from the request's context — a reader that loaded the old
catalog just before the commit and `SET` it just after the first delete is cleared by the second. A
`DELETE` failure is logged but never rolls back or fails the write (CAT-FAIL-1) — the 60 s TTL
self-heals regardless.

The `DepartmentCatalogChanged` publish (CAT-1/CAT-2) runs after the invalidation, on a context
detached from the request's cancellation and capped at 3 s (`eventPublishTimeout`), so neither a
client disconnect nor a hung SNS call affects the already-committed write; a failure is logged.

## Failure invariants (LLD §11.2)

| # | Invariant |
|---|-----------|
| CAT-FAIL-1 | This service's own cache (`cat:*`) is advisory; Postgres is the source of truth. A cache miss or Valkey outage falls through to Postgres, never to a wrong answer. |
| CAT-FAIL-2 | A Catalog Service outage never produces an *incorrect* authorization/entitlement decision downstream — at worst a **stale** one, bounded by TTL then the 24 h stale-if-error ceiling, because every consumer treats this service's data as a cached snapshot, never a live dependency of the request path it protects. |
| CAT-FAIL-3 | Writes are all-or-nothing (`RunInTx`): each changes one business row and enqueues its audit entry in the same transaction (LLD §7.6.1). A committed write always has its audit entry, a rolled-back one never does; no partial-write failure mode beyond standard Postgres transaction semantics. |
| CAT-FAIL-4 | This service has no transactional *event* outbox and no SQS consumer. SNS publishing is fire-and-forget (`SNSEventNotifier` calls `sns:Publish` directly after the DB commit; a publish failure is logged and discarded — cache TTL is the correctness backstop). The one durable-delivery path is `pending_audit_entries` → AL-5 (`platform-audit` Runner): a crash mid-delivery re-delivers the row once its claim lease lapses, and the stable idempotency key makes that harmless. |

## Failure matrix (LLD §11.1)

| Scenario | Detection | Effect on this service | Effect on callers |
|---|---|---|---|
| This service's DB down | `/readyz` fails | Marks itself not-ready; writes rejected `503` | Core/Group Mapping serve from cache (TTL, then stale-if-error); no impact to Core's I-8 hot path |
| This service fully down (pod-level) | Envoy circuit-breaker / connection refused | n/a | Same as above — cache/stale-if-error absorbs it; a CAT-1/2/5 write fails `503` until recovery, blocking only operator actions |
| CAT-I1/CAT-I2 call times out | Caller-side timeout (50 ms budget) | No effect | Caller falls through to its `:stale` key; if that's *also* empty (e.g. a brand-new Core replica on first boot), the caller's admin/JIT write path returns `503 catalog_unavailable` — never a silently wrong answer |
| Optimistic-lock conflict on CAT-2/CAT-5 | `record_version` mismatch | `409 optimistic_lock_conflict` | Caller re-fetches and retries |
| A CAT-1/2/5 write succeeds but the cache `DEL` fails | Logged error, post-commit | Self-heals within 60 s TTL | None |
| Audit Log unreachable or returning `429`/`5xx` | `iam_catalog_admin_audit_delivery_total{outcome="error"}`; `IAMCatalogAdminAuditDeliveryStalled` after 15 min | None on writes; entries stay pending with backoff, delivered on recovery (parked `failed` only once `AUDIT_DELIVERY_MAX_ATTEMPTS` is spent) | None |
| Delivery not configured (`AUDIT_LOG_BASE_URL` unset) | `iam_catalog_admin_audit_delivery_enabled == 0`; `IAMCatalogAdminAuditDeliveryStalled` after 15 min of pending rows | None on writes; entries accumulate durably, delivered once the URL is set | None |
| AL-5 doesn't know the entry type yet (`422 UNKNOWN_ENTRY_TYPE`, e.g. `config.plan.trial_profile.updated` against an Audit Log older than v0.2.0) or refuses the caller (`401`/`403`) | `outcome="error"`; `platform_audit_*` (`skew`/`not_admitted`) | Row waits, not parked; delivered once Audit Log accepts it | None |
| AL-5 permanently rejects an entry (any other `4xx`) | `outcome="failure"`; `IAMCatalogAdminAuditEntriesRejected` | Row parked `failed` — that change is missing from the audit trail until requeued (`catalog-admin-config audit-admin requeue`) | None |

# Migration History (Wave 1 — complete)

This service was extracted from `iam-org-membership` (Core) per ADR-0007 Wave 1. **All four
expand/contract steps have executed and are verified against Core's actual shipped code** (not
just its docs) — this is not a still-pending plan.

1. **Expand** — `catalog_admin` database + `departments`/`plans` tables created (byte-identical
   shape to Core's originals); Core's rows exported/replicated in. Core's own tables/triggers
   remained fully live throughout.
2. **Cut over reads** — Core's `om:plans`/`om:departments` cache-population code now calls
   CAT-I2/CAT-I1 instead of a local `SELECT` (same cached value, new origin).
3. **Cut over writes** — this service became writer of record for both tables; Core's old
   operator handlers (O-1/O-2/O-3/O-5/O-6) went through a documented `410 Gone` soak.
4. **Contract** — `fk_tenants_plan`/`fk_td_department`/`fk_gdm_department` converted from DB FKs
   to application-level checks against the `om:departments`/`gm:departments`/`om:plans` caches
   (§8); the `410`-returning handlers were removed from Core entirely; `departments`/`plans`
   dropped from Core's schema (Core's migration `000013_drop_catalog_tables.up.sql`); retired IDs
   (O-1, O-2, O-3, O-5, O-6) were not reused.

**This service is now Core's sole system of record for both tables, with no fallback on Core's
side.** Core no longer has local `departments`/`plans` tables at all — a `CatalogAdminClient`
call failure coinciding with an empty/expired `om:*` cache past the 24 h stale-if-error ceiling is
now a hard failure for Core's department/plan-dependent writes, not a degraded-but-functional one.
**Rollback past this point requires restoring Core's tables from the pre-drop snapshot and
replaying any Catalog-Service-only writes since cutover** — reversibility ended when step 4
executed; see LLD §12 for the full historical record and Appendix C (§22) for the (now largely
historical) recovery runbooks.
