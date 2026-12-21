# Architecture

This document describes the internal structure, dependency rules, and runtime data flows of `iam-catalog-admin`.

`iam-catalog-admin` is a **private Go service** (`github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin`, Go 1.26.11) deployed as a containerised microservice (HPA 2–4 replicas), refining the platform's decomposition ADR-0007 (LLD v1.60) and ADR-0009 (Company Defined Roles, 2026-12-21). It owns the platform's **three** reference catalogs:

- **`departments`** — global, non-tenant-scoped operator-managed list; extracted from Org & Membership per ADR-0007 Wave 1.
- **`plans`** — global, non-tenant-scoped three-tier entitlement catalog; extracted per ADR-0007 Wave 1.
- **`roles`** — tenant-scoped role catalog (ADR-0009). Platform-default roles have `tenant_id IS NULL`; tenant custom roles have `tenant_id = <uuid>`. Application-level scoping only — no RLS/GUC on this table.

It ships as **one binary, one process**: `cmd/catalog-admin-config` serves the entire HTTP surface — public, operator, tenant (CAT-R*), and mesh-internal — with no separate worker process, no CronJob, no second binary. Its one background task, `platform-audit`'s outbox Runner that delivers CAT-1/CAT-2/CAT-5/CAT-R1/CAT-R3 audit entries to the Audit Log Service's AL-5 ingest (CAT-D14), is a goroutine inside that same process.

**Does not own:** the audit trail itself (the Audit Log Service is the system of record; this service only buffers entries in `pending_audit_entries` until delivered); the per-tenant feature-flag override delta (`tenants.feature_flags` — stays on Core's own `tenants` row; this service supplies only the baseline `plans.feature_set`, and Core merges the two at I-8 read time); role assignments (Org & Membership owns them); pricing/billing (Billing Service); usage metering against the entitlement ceilings this service defines (Usage & Metering Service); I-8 hot-path entitlement resolution (AuthZ Enrichment, via Core — this service has no relationship with AuthZ Enrichment at all, direct or indirect); tenant-facing department/plan *management* (`GET /api/v1/tenants/:id/departments` stays in Core); credentials, MFA, JWT issuance (Keycloak, via Realm Provisioner).

---

## Layer model

Clean/hexagonal architecture, same convention as `iam-org-membership`, scaled down to three aggregates (departments, plans, roles). `roles` is the only aggregate with a `tenant_id` column, used for application-level scoping — not for a GUC or RLS policy. Inner layers have **zero knowledge** of outer layers; dependencies always point inward.

> Source: [`docs/architecture/mermaid/layer-model.mmd`](docs/architecture/mermaid/layer-model.mmd)

```mermaid
graph TD
    subgraph cmd["Composition Root — cmd/catalog-admin-config/"]
        main["main.go\nwire pool + cache + repos + services + handlers\nrouter registration · graceful shutdown"]
        auditwire["audit_delivery.go\nnewAuditOutbox · platform-audit Enqueuer + Runner\nlegacy audit metrics (Observer)"]
    end
    subgraph core["Core — internal/core/"]
        service["service/\nDepartmentService · PlanService · RoleService\nbusiness rules + cat:* cache read-through (roles: uncached)"]
        port["port/\nDepartmentRepository · PlanRepository · RoleRepository · Cache · EventNotifier\nWithAuditRequest"]
        domain["domain/\nDepartment · Plan · Role · RolePatch · BrandingLevel · TenantPlan\nAuditEntry · AuditKey · DomainError catalogue"]
    end
    subgraph adapter["Adapters — internal/adapter/"]
        http["inbound/http/\nGin handlers (dept/plan/role) · DTOs · middleware\nRequireOperatorRole · RequireTenantAdminOrOwnerRole · RequireInternalRole\nerror-model translation · wrapBindErr"]
        pg["outbound/postgres/\nrepositories (dept/plan/role) · in-transaction audit enqueue (audit_outbox.go)\nmigrations (000001–000005) · MigrateSchema"]
        valkey["outbound/valkey/\nCache implementation"]
        events["outbound/events/\nSNSEventNotifier · NoopEventNotifier\nGlueCodec · ValidatingCodec"]
        metrics["outbound/metrics/\niam_catalog_admin_* Prometheus metrics"]
    end
    subgraph lib["Shared library — platform-audit"]
        platformaudit["auditoutbox\nEnqueuer · Runner (AL-5 delivery)\nAdoptAsBuilt · ApplySchema"]
    end
    subgraph pkg["Shared Packages — pkg/"]
        requestctx["requestctx/\nRequestContext{UserID, TenantID, Roles}\nHasRole · IsOperator · IsSystem"]
    end

    main --> http
    main --> pg
    main --> valkey
    main --> events
    main --> service
    main --> auditwire
    auditwire --> pg
    auditwire --> metrics
    auditwire --> platformaudit
    http --> service
    http --> requestctx
    http --> metrics
    service --> port
    service --> domain
    pg -.implements.-> port
    valkey -.implements.-> port
    events -.implements.-> port
    pg --> platformaudit
    pg --> metrics
    valkey --> metrics
```

**Rule:** `domain` ← `port` ← `service` ← `adapter` ← `cmd`. Nothing in `internal/core/` imports
`internal/adapter/`. Enforced in CI via `go-arch-lint` (`.go-arch-lint.yml`,
`.github/scripts/arch-lint.sh`), not just review. `deepScan: false` is deliberate — a deep scan
would flag `main.go`'s composition-root wiring (constructing an adapter and passing it into a
service constructor) as a cross-layer violation, which is how Clean Architecture is supposed to
work at that one seam, not a defect. Eleven components in total: `domain`, `port`, `service`, `requestctx`,
`observability` (`adapter/outbound/metrics` — cross-cutting), `pgstate` (`pkg/pgstate` — SQLSTATE
class 57/58 helper shared by both adapter layers, which cannot import each other),
`adapters_inbound` (may import `service`/`port`/`domain`/`requestctx`/`observability`/`pgstate`),
`adapters_outbound` (`postgres`, `valkey`, `events` — may import `port`/`domain`/
`observability`/`pgstate`), `docs_swagger`, `api_embed`, `cmd`.

---

## Package dependency graph

Arrows represent Go `import` relationships (module-internal only) — this graph mirrors
`.go-arch-lint.yml` component-by-component, at a finer grain than the layer model above.

> Source: [`docs/architecture/mermaid/package-dependencies.mmd`](docs/architecture/mermaid/package-dependencies.mmd)

```mermaid
graph LR
    main(["cmd/catalog-admin-config\nmain.go · audit_delivery.go"])

    http(["adapter/inbound/http"])
    pg(["adapter/outbound/postgres"])
    valkey(["adapter/outbound/valkey"])
    events(["adapter/outbound/events"])
    metrics(["adapter/outbound/metrics\n(observability)"])

    dept_svc(["core/service — DepartmentService"])
    plan_svc(["core/service — PlanService"])

    port(["core/port"])
    domain(["core/domain"])
    requestctx(["pkg/requestctx"])

    main --> http
    main --> pg
    main --> valkey
    main --> events
    main --> metrics
    main --> port
    main --> dept_svc
    main --> plan_svc

    http --> dept_svc
    http --> plan_svc
    http --> port
    http --> domain
    http --> requestctx
    http --> metrics

    dept_svc --> port
    dept_svc --> domain
    plan_svc --> port
    plan_svc --> domain

    pg --> port
    pg --> domain
    pg --> metrics
    valkey --> port
    valkey --> metrics
    events --> port

    port --> domain
```

`core/domain` is the dependency sink (no internal imports at all — not even `port`). `core/port`
depends on `domain` only. `requestctx` is a standalone leaf with no internal deps of its own, and
only the inbound HTTP adapter imports it — which is why the operator identity reaches the postgres
adapter's audit enqueue as a `domain.AuditRequest` carried by `port.WithAuditRequest`, not as a
`requestctx.RequestContext`. `api` and `docs/swagger` (imported only by `cmd`) are omitted.
`test/`, `scripts/`, and `deploy/` are outside the linter's scope entirely, so `test/e2e`'s import
of `internal/adapter/inbound/http` (to call the same `NewRouter` production uses) is not part of
the checked runtime graph.

---

## Request flow

Every route sits behind the same middleware chain before reaching a handler: gateway-injected
identity headers (`x-user-id`/`x-tenant-id`/`x-tenant-roles`, no JWT parsing in this service — see
`middleware.go`), an `IdentityBridgeMiddleware` role parse, and a route-group role gate
(`RequireOperatorRole`/`RequireSystemRole` where applicable) plus an in-handler defense-in-depth
re-check. `/api/v1/internal/*` requires the `iam-system` or `commercial-system` role
(`RequireInternalRole`; `commercial-system` is further limited to the plan routes by the allowlist
inside that middleware) and is reachable only over the mesh: the NetworkPolicy admits the API port
from the gateway namespace and the named callers in `networkPolicy.internalCallers` only. Operator routes refuse the `iam-system` and
`commercial-system` service identities. The 30 s request deadline runs innermost in gincommon's observability stack
(`GinConfig.RequestTimeout`), so a timeout is answered — and recorded — as a 503.

The flow below is CAT-I1, the read this service's two real consumers (Core Org & Membership,
Group Mapping Service) depend on to populate their own local caches — the closest thing this
service has to a "hot path," even though it carries none of I-8's latency pressure (≤30ms p99
budget, consulted only on a consumer-side cache miss at 600s TTL, LLD §5.4/§11.1).

> Source: [`docs/architecture/mermaid/request-flow.mmd`](docs/architecture/mermaid/request-flow.mmd)

```mermaid
sequenceDiagram
    participant Core as Core Org & Membership /<br/>Group Mapping Service
    participant MW as Middleware chain
    participant H as InternalHandler
    participant S as DepartmentService
    participant C as Valkey (cat:departments)
    participant DB as Postgres

    Note over Core,MW: CAT-I1 = GET /api/v1/internal/departments<br/>Consumed on every om:departments/gm:departments cache miss (600s TTL) — ≤30ms p99 (LLD §5.4/§11.1)

    Core->>+MW: GET /api/v1/internal/departments (mTLS, mesh-internal)
    MW->>MW: ProtectedMiddlewares (identity headers)
    MW->>MW: IdentityBridgeMiddleware (parse role)
    MW->>MW: RequireSystemRole (iam-system?)
    MW->>+H: c *gin.Context
    H->>H: requireSystem(c) — defense-in-depth re-check
    H->>+S: List(ctx)
    S->>+C: GET cat:departments
    alt cache hit (steady state)
        C-->>-S: cached catalog
    else cache miss or Valkey timeout/outage
        C-->>S: miss (advisory — CAT-FAIL-1, never an error)
        S->>+DB: SELECT * FROM departments ORDER BY code
        DB-->>-S: rows
        S->>C: SET cat:departments (60s TTL)
    end
    S-->>-H: full catalog
    H-->>-MW: 200 { departments[], as_of }
    MW-->>-Core: response

    Note over Core: On failure or empty response, Core/Group Mapping serve their own<br/>om:departments:stale / gm:departments:stale (24h TTL) rather than hard-failing (CAT-D4)
```

Route table, exactly as registered in `router.go`'s `NewRouter` (the single source of truth both
`main.go` and `test/e2e`'s harness call into):

```
GET    /healthz                          (liveness: gincommon.HealthHandler(), 503 only if the
                                           platform-audit Runner has stalled — never on a dependency)
GET    /readyz                           (checks Postgres + Valkey health)
GET    /swagger/*any                     (Swagger UI; active outside `production`, opt-in +
                                           bearer-token-gated via DOCS_ENABLED/DOCS_AUTH_TOKEN
                                           in `production`)
/api/v1  [ProtectedMiddlewares, IdentityBridgeMiddleware, RequireJSONContentType]
  GET    /departments                    CAT-6, any authenticated caller
  GET    /departments/:id                CAT-7, any authenticated caller
  /operator  [RequireOperatorRole]
    POST   /departments                  CAT-1
    PATCH  /departments/:id              CAT-2
    DELETE /departments/:id              CAT-3 (always 405)
    GET    /plans                        CAT-4
    GET    /plans/:code                  CAT-4
    PATCH  /plans/:code                  CAT-5
  /internal  [RequireInternalRole]
    GET    /departments                  CAT-I1, mesh-only (iam-system only)
    GET    /plans                        CAT-I2, mesh-only (iam-system + commercial-system)
    GET    /plans/:code                  CAT-I2a, mesh-only (iam-system + commercial-system, CD-19)
```

`/metrics` is **not** on this router — it's served by a second, independent `http.Server` on its
own `METRICS_PORT` (default `9090`), wired directly in `main.go`, so a NetworkPolicy scrape grant
doesn't also open the API port.

---

## Write flow

Every write commits its business-table change — together with its audit entry in
`pending_audit_entries`, in the same transaction — and invalidates the affected `cat:*` key; a
department write then publishes its best-effort `DepartmentCatalogChanged` hint and a plan write
publishes its best-effort `PlanCatalogChanged` hint (see "Event and outbox flow" below). The diagram is CAT-2; CAT-1 (`Insert`, no pre-image) and CAT-5
(`PlanRepository.Update`, also publishes `PlanCatalogChanged` best-effort) follow the same shape. Unlike `iam-org-membership`, a write here never opens more than one
transaction, and nothing after the commit can fail it: audit delivery to Audit Log happens later,
in the background (see "Audit delivery" below). Inputs are validated before the transaction:
department `code` against `^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`, `name`/`display_name` trimmed and
limited to 200 characters with no control characters. After the commit, the `cat:*` key is deleted
twice (immediately and 2 s later), and the `DepartmentCatalogChanged` publish runs detached from
the request's cancellation and capped at 3 s, logged on failure.

> Source: [`docs/architecture/mermaid/write-flow.mmd`](docs/architecture/mermaid/write-flow.mmd)

```mermaid
sequenceDiagram
    participant Op as Operator caller
    participant MW as Middleware chain
    participant H as DepartmentHandler
    participant S as DepartmentService
    participant R as DepartmentRepository
    participant DB as Postgres
    participant C as Valkey
    participant SNS as SNS (iam-catalog-events)

    Op->>MW: PATCH /api/v1/operator/departments/:id
    MW->>MW: ProtectedMiddlewares (identity headers)
    MW->>MW: IdentityBridgeMiddleware (parse role · port.WithAuditRequest)
    MW->>MW: RequireOperatorRole (platform_operator?)
    MW->>H: c *gin.Context
    H->>H: requireOperator(c) — defense-in-depth re-check
    H->>H: raw-JSON check: code/is_system present? → 422 field_immutable
    H->>S: Patch(ctx, id, name, isActive, recordVersion)
    S->>R: Update(ctx, id, name, isActive, expectedVersion)
    Note over R,DB: one withPool transaction
    R->>DB: SELECT ... FROM departments WHERE id=$1 FOR UPDATE (pre-image, no row → 404)
    R->>DB: UPDATE departments SET ... WHERE id=$1 AND record_version=$2
    DB-->>DB: trg_touch_departments bumps record_version, updated_at
    DB-->>DB: chk_system_department_active may reject (422)
    DB-->>R: updated row, or 0 rows (409 probe)
    R->>DB: INSERT INTO pending_audit_entries (id = AuditKey, entry) ON CONFLICT DO NOTHING
    R->>DB: COMMIT
    R-->>S: *domain.Department, error
    S->>C: DEL cat:departments (invalidate, on success)
    S-)SNS: DepartmentCatalogChanged (on success, best-effort, capped at 3 s)
    Note over S,C: 2 s later: DEL cat:departments again (delayed double delete)
    S-->>H: *domain.Department, error
    H-->>Op: 200 + body, or mapped error status
```

`Update()` (`internal/adapter/outbound/postgres/department_repository.go` /
`plan_repository.go`) delegates to a `deptUpdateFromTx`/`planUpdateFromTx` helper — the same
function the white-box test suite exercises directly — so the tested code path and the shipped
code path are structurally identical, not two copies that could silently diverge.

Inside that one transaction (LLD §7.6.1), the pre-image `SELECT ... FOR UPDATE` is the "before"
half of the audit diff, locked so no other write lands in between (a missing row `404`s there);
after the `UPDATE`, `enqueueAudit` (`audit_outbox.go`, through `platform-audit`'s
`auditoutbox.Enqueuer`) inserts the `config.department.updated` entry
(`domain.DepartmentUpdatedAudit`'s before/after diff) under `domain.AuditKey`. CAT-1's `Insert()`
and CAT-5's `PlanRepository.Update()` enqueue theirs the same way (CAT-5's audit diff covers every plan
column, including `audit_query_window_days`, `llm_token_quota_monthly`, `api_request_budget_monthly`, and `api_rate_limit_rps`, plus each `feature_set.<key>`). A no-op PATCH bumps no
`record_version` and enqueues nothing. The caller identity reaches the repository as a
`domain.AuditRequest` on the context (`IdentityBridgeMiddleware` → `port.WithAuditRequest`), so no
repository port or service signature changed.

## Audit delivery

Delivery is `platform-audit` v0.1.1 in outbox mode (iam-adopters §5.2). `newAuditOutbox`
(`cmd/catalog-admin-config/audit_delivery.go`) builds one `auditoutbox.Enqueuer`, injected into
both repositories (`WithAuditEnqueuer`), and one `auditoutbox.Runner` per pod on the app pool —
`pending_audit_entries` has no RLS, so that pool sees every row. The Runner delivers rows to Audit
Log's AL-5 direct-write ingest (`POST /api/v1/internal/audit-entries`) every
`AUDIT_DELIVERY_INTERVAL` (5s), up to `AUDIT_DELIVERY_BATCH_SIZE` (50) rows per claim:

> Source: [`docs/architecture/mermaid/audit-delivery.mmd`](docs/architecture/mermaid/audit-delivery.mmd)

```mermaid
sequenceDiagram
    participant W as Write transaction<br/>(department/plan repository)
    participant DB as Postgres (pending_audit_entries)
    participant RN as platform-audit Runner<br/>(one per pod, app pool)
    participant AL as Audit Log AL-5<br/>POST /api/v1/internal/audit-entries
    participant O as platform_audit_* metrics<br/>(recorded by the library)

    W->>DB: enqueueAudit → Enqueuer.Enqueue (same tx)<br/>id = Idempotency-Key = AuditKey, tenant_id = PlatformTenantID
    Note over W,DB: invalid entry: logged, counted, skipped — the write commits<br/>other DB error: the write rolls back

    loop every AUDIT_DELIVERY_INTERVAL (5s)
        RN->>DB: claim up to AUDIT_DELIVERY_BATCH_SIZE due rows under a lease<br/>(AUDIT_DELIVERY_CLAIM_LEASE, default max(1m, timeout + 35s))
        DB-->>RN: claimed rows
        loop each claimed row
            RN->>AL: Idempotency-Key, x-tenant-roles: iam-system,<br/>x-user-id: …00a1, x-tenant-id: platform tenant
            alt 201 / 200 (replay)
                AL-->>RN: ok
                RN->>DB: DELETE row
                RN->>O: deliveries_total{outcome=success, reason=delivered}
            else 429 / 5xx / transport error
                AL-->>RN: transient
                RN->>DB: retry with backoff (≤ AUDIT_DELIVERY_BACKOFF_MAX, 5m);<br/>parked 'failed' after AUDIT_DELIVERY_MAX_ATTEMPTS (50)
                RN->>O: deliveries_total{outcome=error, reason=retry}
            else 422 UNKNOWN_ENTRY_TYPE (skew) / 401 / 403 (not_admitted)
                AL-->>RN: not yet accepted
                RN->>DB: row waits (not parked)
                RN->>O: deliveries_total{outcome=error, reason=skew / not_admitted}
            else other 4xx
                AL-->>RN: rejected
                RN->>DB: park row 'failed'
                RN->>O: deliveries_total{outcome=failure, reason=rejected}
            end
        end
        RN->>O: backlog sample → pending / waiting / failed entries
    end
```

- **Enqueue** — inside the write's transaction. `tenant_id` is `audit.PlatformTenantID` (Audit
  Log's platform-scope tenant), written at enqueue since every entry here is global. The key is
  `domain.AuditKey` = `uuidv5(<table>:<id or code>:<record_version>:<updated_at µs>)` (unique even
  after a restore rolls `record_version` back), passed verbatim with `EnqueueConfig.IDFromKey`, so
  row id = `Idempotency-Key` exactly as the pre-library code wrote it and a redelivery never
  double-records. An entry the library rejects as invalid is logged, counted and skipped — the
  write still commits (PA-INV-1); any other DB error rolls the write back.
- **Claim** — the Runner **leases** each claimed row (`AUDIT_DELIVERY_CLAIM_LEASE`, default
  max(1m, `AUDIT_LOG_TIMEOUT` + 35s)), so replicas never double-claim or re-send a row mid-batch.
- **Deliver** — as the `iam-system` principal (`x-tenant-roles: iam-system`, `x-user-id: …00a1`,
  `x-tenant-id` = the platform tenant, `Idempotency-Key`). `201`/`200` deletes the row;
  `429`/`5xx`/transport errors retry with backoff up to `AUDIT_DELIVERY_BACKOFF_MAX` (5m), and the
  row is parked `failed` once `AUDIT_DELIVERY_MAX_ATTEMPTS` (50) is spent; `422 UNKNOWN_ENTRY_TYPE`
  (skew — Audit Log doesn't know the type yet) and `401`/`403` (`not_admitted`) wait without being
  parked; any other `4xx` parks it `failed`. Parked rows are requeued, discarded or resolved with
  `catalog-admin-config audit-admin` (requeue / discard / resolve over `auditoutbox`'s audited helpers).
- **Taxonomy** — all four entry types, including CAT-5a's `config.plan.trial_profile.updated`
  (iam-audit-log v0.2.0), are in Audit Log's taxonomy; `test/unit/audit_types_test.go` and
  `make audit-typecheck` check them against the copy platform-audit v0.1.2 pins.
- **Metadata cap** — `capMetadata` keeps each entry's `metadata` within AL-5's 8 KiB limit: an
  oversized entry (a large `feature_set` replacement, a very long name) records `truncated: true`
  plus the sorted `changed_fields` (or only `changed_field_count`) instead of before/after values,
  rather than being permanently rejected with `422 metadata_too_large`.
- **Off until configured** — with `AUDIT_LOG_BASE_URL` unset the Runner has no client and
  entries accumulate durably, so nothing is lost if this service deploys before Audit Log. The
  backlog gauges are still reported and `platform_audit_delivery_enabled` is `0`, so a
  forgotten URL still raises `PlatformAuditDeliveryStalled`.
- **Fails fast on misconfiguration** — a malformed `AUDIT_*` value (`config.FromLookup`;
  `AUDIT_SOURCE_SERVICE` must be `iam-catalog-admin`) fails startup in `validateRequiredEnv`, and
  `auditoutbox.CheckEnqueueAccess` fails it if the app role can't insert into the table.
- **Liveness** — `/healthz` checks `runner.Alive()` (`RouterConfig.AuditRunner`): it fails only
  when the delivery loop itself has stalled, never on an Audit Log outage, and is not in `/readyz`.
- **Shutdown** — after the HTTP drain, `runner.Stop` (10–15 s, the in-flight batch) runs in parallel
  with the metrics server's 10 s shutdown; a delivery it cuts off is retried later under the same key.

`pending_audit_entries` is a delivery buffer, not an audit store — the distinction from the local
`audit_log` table CAT-D10 rejected. Nothing on the request path calls Audit Log, so a down or slow
Audit Log never fails or slows a write.

## Provisioning flow

**None.** This service has no entity lifecycle to provision — `departments` and `plans` are
seeded once, at migration time (10 system departments, 3 plan tiers), and every row after that is
either an operator-created department (CAT-1) or an edit to an existing row. There is no signup,
trial, or realm-creation flow analogous to `iam-org-membership`'s Provisioning flow for this
service to diagram.

## Delegation touchpoints

**One inbound caller: `iam-delegation` → CAT-7.** `iam-delegation` calls
`GET /api/v1/departments/:id` (CAT-7) synchronously at grant time (DLG-2/DLG-5) to validate that
a `scope=department` delegation's `scope_id` references an existing, active department. The call
is fail-closed: a 404 or `is_active=false` response returns `422 invalid_scope_id`; a 5xx returns
`503 catalog_admin_unavailable`. This service does not own any concept of a user, a delegate, or
an out-of-office coordination — neither table carries a `user_id` or any per-tenant actor. The
CAT-7 call is purely a catalog membership check, not a delegation concern; see "Does not own"
above for what this service explicitly excludes.

---

## Cache strategy

Valkey is **advisory-only** (CAT-FAIL-1) end to end — a miss, timeout, or outage always falls
through to Postgres; it never becomes the source of truth for a request. `valkey.New` hardcodes
tight timeouts (100 ms dial, 50 ms read/write) rather than reading an env var, on the theory that
a slow cache must degrade to a fast miss, not stall the request.

> Source: [`docs/architecture/mermaid/cache-strategy.mmd`](docs/architecture/mermaid/cache-strategy.mmd)

```mermaid
flowchart TD
    A["Departments(ctx) / Plans(ctx) call"] --> B{"cat:departments\n/ cat:plans\nprimary key hit?"}
    B -- yes --> Z["return cached catalog"]
    B -- no --> C["query Postgres"]
    C --> D{"query error?"}
    D -- no --> E["populate cat:* (60s TTL)\nreturn catalog"]
    D -- yes --> F["log error"]
    F --> G["return dependency_unavailable\n(CAT-FAIL-1: cache is advisory,\nPostgres is the source of truth)"]

    subgraph consumer["Consumer side (e.g. iam-org-membership) — LLD §6"]
        H["CatalogReader.Departments/Plans"] --> I{"om:departments\n/ om:plans hit?\n(600s TTL)"}
        I -- yes --> J["return cached catalog"]
        I -- no --> K["call CAT-I1/CAT-I2"]
        K --> L{"call succeeds?"}
        L -- yes --> M["populate om:* (600s)\n+ om:*:stale (24h)\nreturn catalog"]
        L -- no --> N{"om:*:stale hit?\n(24h TTL)"}
        N -- yes --> O["serve stale + log warning\n(CAT-D4)"]
        N -- no --> P["ErrCatalogServiceUnavailable\n— never a silent wrong answer"]
    end
```

**Invalidation is a delayed double delete.** A write deletes its `cat:*` key after the commit and
again 2 s later (`internal/core/service/cache_invalidation.go`). Otherwise a read that loaded the
catalog just before the commit could re-`SET` the old copy just after the first delete and serve
it for the full 60 s TTL — after the event had already told consumers to reload. Failed deletes are
logged; the TTL stays the backstop.

Full key/TTL/invalidation table: `CACHE_DESIGN.md`. The short version: this service's own cache
(`cat:*`, 60s) exists only to shield its own Postgres from `GET /departments` traffic; it is never
the reason a write becomes visible or invisible. The two-tier consumer-side pattern
(`om:*`/`om:*:stale`) is a genuinely new pattern introduced by this extraction — nothing in
`iam-org-membership` had a stale-if-error fallback before this.

---

## Data model overview

```sql
-- departments (10 system rows seeded by migration; operator-added rows have is_system=false)
id, code (unique, immutable), name, is_system (immutable), is_active,
record_version, created_at, updated_at
-- triggers: touch_row, prevent_department_delete, prevent_department_code_change,
--           prevent_system_department_name_change

-- plans (exactly 3 rows: starter/pro/enterprise — PK is the code, no create/delete)
code (PK), display_name, workflow_template_limit (nullable = unlimited),
tender_limit (nullable = unlimited), trial_duration_days, sso_enabled,
custom_branding (none|logo), audit_query_window_days (int > 0),
llm_token_quota_monthly (nullable = unlimited), api_request_budget_monthly (nullable = unlimited),
api_rate_limit_rps (nullable = unlimited), feature_set (jsonb),
record_version, created_at, updated_at
-- Seed: starter 5/25/14d/false/none/365/500K/250K/10; pro 50/250/30d/true/logo/1095/5M/2.5M/50;
--       enterprise NULL/NULL/30d/true/logo/2555/25M/25M/200
-- trigger: touch_row
```

Full DDL: `internal/adapter/outbound/postgres/migrations/000001_init_schema.up.sql` — one
consolidated migration (tables + all plan columns including the three metered-quota columns
`llm_token_quota_monthly`/`api_request_budget_monthly`/`api_rate_limit_rps` added for CD-16,
corrected seed values per Commercial HLD §6.2 + audit_query_window_days per CAT-D15 + seed data,
lifecycle-enforcement triggers, and the single `catalog_admin_app` DB role), consolidated while
this service was pre-production and no environment had applied an earlier history.
It also creates the audit delivery buffer (formerly `000002_pending_audit_entries`, folded in by PR #36,
along with the former `000003_plan_trial_profiles`):

```sql
-- pending_audit_entries (audit delivery buffer — rows deleted once Audit Log accepts them)
id (PK, = AL-5 Idempotency-Key), entry (jsonb), status (pending|failed), attempts,
last_error, next_attempt_at, created_at
-- index: idx_pending_audit_entries_due (next_attempt_at) WHERE status = 'pending'
-- grant: catalog_admin_app SELECT/INSERT/UPDATE/DELETE (the one table it may delete from)
```

`departments` and `plans` are **standalone, with no foreign key to each other or to any tenant-scoped table** —
the direct consequence of neither carrying a `tenant_id`. The two soft relationships a reader might
expect (`tenant_departments.department_id`, `tenants.plan`) are Core's own app-level checks against
its cached `om:departments`/`om:plans` copies, not database foreign keys — this service's own
schema encodes neither.

---

## Event and outbox flow

This service publishes **three event types** to SNS topic `iam-catalog-events`:
- `DepartmentCatalogChanged` — after every CAT-1/CAT-2 write
- `PlanCatalogChanged` — after every CAT-5/CAT-5a write
- `RoleCatalogChanged` — after every CAT-R1/CAT-R3 write (ADR-0009)

The publish is best-effort, fire-and-forget. It consumes zero events.

**Design: best-effort, fire-and-forget (no transactional outbox)**

Each notification is published via `platform-events.Publisher` (backed by `events.NewSNSPublisher`)
after the DB write commits, inside the respective service's `notify()` method. `SNSEventNotifier`
holds three separate publishers — one per `EventType` MessageAttribute — so SQS filter policies can
route each event type to its own queue(s). The publish runs on a context detached from the request's
cancellation and capped at 3 s. A publish error is logged and never causes the originating response
to fail. This is an **advisory cache-invalidation hint**, not a durable lifecycle event:

- **No at-least-once guarantee** — if the service crashes between the DB commit and the SNS publish
  the event is lost. Acceptable: cache TTLs self-heal consumers within 60 s–11 minutes.
- **No transactional outbox** — `platform-events.Publisher` is used for SNS publishing only.
- **Glue-framed, like every IAM event.** The publisher codec is `ValidatingCodec(GlueCodec)`:
  payload validated against the embedded schema, version resolved once at startup by definition
  (`GetSchemaByDefinition`, must be `AVAILABLE`).
- **Conditional activation** — `SNSEventNotifier` is wired only when `CATALOG_SNS_TOPIC_ARN` is set.
  With the topic set, `GLUE_REGISTRY_NAME` is required outside dev.

**SNS/SQS topology (all three event types, one topic):**

```
iam-catalog-admin
      │  sns:Publish (EventType filter routes per queue)
      ▼
iam-catalog-events (SNS topic)
      │
      │  EventType = DepartmentCatalogChanged
      ├── catalog-orgm-q (SQS)            → iam-org-membership clears om:departments
      ├── catalog-groupmap-q (SQS)        → iam-group-mapping  clears gm:departments
      │
      │  EventType = PlanCatalogChanged
      ├── catalog-orgm-plans-q (SQS)      → iam-org-membership clears om:plans
      │
      │  EventType = RoleCatalogChanged
      ├── catalog-orgm-q (SQS)            → iam-org-membership clears om:roles
      ├── catalog-groupmap-roles-q (SQS)  → iam-group-mapping  clears gm:roles
      └── catalog-realm-q (SQS)           → iam-realm-provisioner updates Keycloak requires-mfa
```

See `api/asyncapi.yaml` for the full event contract and `internal/adapter/outbound/events/
sns_notifier.go` for the implementation.

---

## Observability stack

How this service implements the Enterprise Platform Observability Standard (identity, tiers, CI checks, SLOs), the generated metric inventory, renamed metric names and the alert runbooks are in [`docs/observability/`](docs/observability/README.md).

Two observability concerns run per request: Prometheus metrics (synchronous, in-process) and
OpenTelemetry spans (async, OTLP export, gated on `OTEL_EXPORTER_OTLP_ENDPOINT`).
`gincommon.ObservabilityMiddlewares` and `catmetrics.Register()` are wired once in
`cmd/catalog-admin-config/main.go`, before any collector registration, so business + pgcommon
metrics land on the same `gincommon.MetricsRegisterer()` and one `/metrics` scrape (on the
dedicated `METRICS_PORT`, never sharing a listener with the API surface) serves HTTP + business +
pg collectors together.

- **Metrics** — `iam_catalog_admin_requests_total{route,status}` /
  `iam_catalog_admin_request_duration_seconds{route}` (LLD §11.2's own business-level request
  rollup, a Histogram feeding both the §11.1 SLOs and `deploy/monitoring/slo-rules.yml`'s
  burn-rate alerts — CAT-D13, §16, recorded by `requestMetricsMiddleware`),
  `iam_catalog_admin_writes_total{table,op}` (incremented once per write, in the repository),
  `iam_catalog_admin_optimistic_lock_conflicts_total{table}` (feeds the §11.5 alert),
  `iam_catalog_admin_cache_hits_total{key}` / `iam_catalog_admin_cache_misses_total{key}`
  (`internal/adapter/outbound/metrics`), plus the generic per-route HTTP metrics
  (`platform_http_requests_total`/`platform_http_request_duration_seconds`) `platform-gincommon`
  registers for free and `platform_db_*` pool/query instruments from `pgmetrics.InitWithIdentity`
  (called before `pgcommon.NewPool`) — all on
  `gincommon.MetricsRegisterer()`.
  Prefixed `iam_catalog_admin_` (`<domain>_<service>_<metric>`, the Enterprise Platform
  Observability Standard's Tier 3 naming) with `{domain, service, environment}` const labels
  (`gincommon.Config.Domain = "iam"`); the earlier `catalog_admin_*` names were removed with no
  compatibility period (never deployed).
  Audit delivery registers no `iam_catalog_admin_*` metric (the legacy ones were retired in
  platform-audit release N+1). The library adds
  its own `platform_audit_*` metrics and `platform_dependency_request_seconds{dependency="auditlog",
  operation="write_entry"}` (the same series as before); its alert rules are vendored as
  `deploy/helm/files/platform-audit.rules.yml` (raw twin `deploy/monitoring/platform-audit-rules.yml`)
  with the dashboard `deploy/monitoring/dashboards/platform-audit.json`.
- **Tracing** — OTel via `gincommon.InitTracingWithConfig` (always installed, with the same
  service/version/domain/environment identity as metrics; OTLP export is a no-op until
  `OTEL_EXPORTER_OTLP_ENDPOINT` is set, and `OTEL_TRACES_EXPORTER=none` turns it off), plus a
  `db.query` span per query via `gincommon.NewSpanTracer`, and an `otelhttp` client span per AL-5
  delivery.
- **Logs** — structured (Zap), via `platform-gincommon/v2/pkg/logger`.
- **Dashboards** — `deploy/monitoring/dashboards/catalog-admin-requests-writes.json` (request
  rate/latency per route, `cat:departments`/`cat:plans` cache hit ratio, optimistic-lock-conflict
  rate) is the one dashboard this repository builds; the more important signal for diagnosing a
  degraded caller is **consumer-side** `om:departments`/`om:plans`/`gm:departments` cache-miss rate
  and stale-if-error activation count, which live in Core's/Group Mapping's own dashboards, not
  here — this service's own dashboards can look entirely healthy while a consumer is already
  degraded onto its stale-if-error fallback.
- **SLO burn-rate alerting** — `deploy/monitoring/slo-rules.yml`, a standalone multi-window
  burn-rate rule file (mirroring `iam-org-membership`'s own `slo-rules.yml` pattern) computed from
  `iam_catalog_admin_request_duration_seconds_bucket`, grouped by route class exactly as LLD §11.1's
  own SLO table groups them (public department reads at 40ms, internal bulk reads at 30ms,
  operator routes at 100ms).

---

## Row-Level Security (RLS) and GUC injection

**None — by design, not by omission.** Neither `departments` nor `plans` (nor
`pending_audit_entries`) carries a `tenant_id`; there is no RLS policy on any of them, no `app.tenant_id` GUC to inject, and no `GUCProvider`
passed to `pgcommon.NewPool`. This is the one IAM service in the stack with no RLS layer at all,
because both tables are global reference data, not tenant-scoped rows. `x-tenant-id` is still a
required, 401-enforced gateway-injected header on every route (consistency with every other IAM
service's identity-header contract, CAT-D12) — but the parsed value is never read anywhere in this
service's code, confirmed by a repo-wide `grep -rn "\.TenantID\b"` finding only the one parse site
in `IdentityBridgeMiddleware`.

---

## Concurrency and optimistic locking

Both tables carry `record_version`, bumped by the shared `touch_row()` `BEFORE UPDATE` trigger.
Writers pass back the version they last read; a mismatch returns 0 rows affected, which the
repository probes to disambiguate a `404` (row no longer exists) from a `409
optimistic_lock_conflict` (someone else won) — the response body's `record_version` field lets the
caller re-read and retry without a second round trip:

```go
tag, err := tx.Exec(ctx,
    "UPDATE departments SET name=$1 WHERE id=$2 AND record_version=$3",
    newName, departmentID, expectedVersion,
)
if tag.RowsAffected() == 0 {
    // probe: does the row still exist? if so, it's a conflict, not a 404
    return domain.NewError(domain.ErrOptimisticLockConflict, "...").WithDetails(...)
}
```

Given how rare writes are on this service (operator-driven, not request-rate-scaled), a sustained
nonzero `iam_catalog_admin_optimistic_lock_conflicts_total` rate is itself diagnostic of a caller
retry-storm or a tooling bug, not expected contention (LLD §9.1).

---

## Failure domains

**Consistency invariants:**
- **Every write changes a single business row** (CAT-FAIL-3), and CAT-1/CAT-2/CAT-5 enqueue their
  audit entry in that same repository transaction (plus a `FOR UPDATE` pre-image read on updates)
  — so a committed write always has its audit entry and a rolled-back one never does. Everything
  lives inside one repository call, so there is no `TxRunner` abstraction anywhere in this
  codebase, unlike `iam-org-membership`.
- **A Catalog Service outage never produces an incorrect authorization or entitlement decision
  downstream** (CAT-FAIL-2) — at worst it produces a *stale* one (bounded by TTL, then by the 24h
  stale-if-error ceiling), because every consumer treats this service's data as a cached snapshot,
  never a live dependency of the request path it protects.

**Failure invariants:**
- **CAT-FAIL-1** — Cache is advisory; Postgres is the source of truth. A cache miss or Valkey
  outage falls through, never to a wrong answer.
- **CAT-FAIL-4** — No transactional *event* outbox, no SQS consumer. `DepartmentCatalogChanged` is
  published best-effort via `platform-events.Publisher` after the DB commit, capped at 3 s; a
  publish failure is logged and the write still succeeds (cache TTL is the correctness backstop —
  CAT-D7). The one durable-delivery
  path is `pending_audit_entries` → AL-5 (`platform-audit`'s Runner): a crash mid-delivery
  re-delivers the row once its claim lease lapses, and the stable idempotency key makes that harmless.
- **`/readyz` fails on a Valkey-only outage** (CAT-D11) even though the cache is otherwise
  advisory — a *sustained* outage, unmonitored, would otherwise silently amplify load onto
  Postgres with no external signal until it too degrades; `readyz` failing fast surfaces the
  problem instead, at the cost of pulling a pod from rotation over what is, per-request, a
  harmless miss.

**Dependency degradation matrix** — this service has no outbound dependency on the request path
to degrade against (it is a leaf there). Its one outbound call, Audit Log AL-5, is background-only:
while Audit Log is down (or `AUDIT_LOG_BASE_URL` is unset), writes are unaffected and entries wait durably
(`PlatformAuditDeliveryStalled`; `PlatformAuditEntriesParked` if AL-5
permanently rejects one). Every row below describes the posture **its two consumers** take on a
call *to* this service:

| Operation | Caller | Posture | On failure |
|---|---|---|---|
| `GET /api/v1/internal/plans` (CAT-I2) | Core (I-8 projection layer) | cache + last-known-good | Warm cache → zero impact; cold + this service down → Core serves `om:plans:stale`, never blocks I-8 |
| `GET /api/v1/internal/departments` (CAT-I1) | Core (admin/JIT writes) | cache + last-known-good | Admin/JIT write path degrades; never on I-8 |
| `GET /api/v1/internal/departments` (CAT-I1) | Group Mapping (JIT writes) | cache + last-known-good | Same posture as Core's own use |

---

## Key invariants

| Invariant | Where enforced |
|---|---|
| Cache is never the source of truth (CAT-FAIL-1) | Every read path falls through to Postgres on a miss/timeout/outage |
| Every write changes one business row, with its audit entry in the same transaction (CAT-FAIL-3) | No partial-write failure mode beyond standard Postgres semantics; a committed CAT-1/2/5 write always has its `pending_audit_entries` row |
| Audit delivery never fails or slows a write (CAT-D14) | Only the background `platform-audit` Runner calls AL-5; nothing on the request path waits on Audit Log |
| `DepartmentCatalogChanged` published best-effort after CAT-1/CAT-2 (CAT-EVT-1) | Fire-and-forget via `platform-events.Publisher` (`SNSEventNotifier`); publish error never fails the write; cache TTL is the correctness backstop (see "Event and outbox flow") |
| No events consumed (CAT-EVT-2) | No SQS consumer, no `processed_events` table. Uses `platform-events.Publisher` for SNS publishing only (no outbox, no consumer); the payload is Glue-framed (CAT-EVT-3). |
| Department `code` is globally unique and immutable after creation (D-2/D-10) | Enforced by DB trigger (`prevent_department_code_change`), not Go |
| Departments are never hard-deleted (D-4/OP-3) | `DELETE` always returns `405`; retirement is `is_active=false` only |
| `plans` is PATCH-only — no create/delete API (PLAN-4) | The tier set is fixed to the `tenant_plan` ENUM |
| `NULL` = unlimited for `workflow_template_limit`/`tender_limit` (CAT-D6) | A nullable-limit representation, not a `-1` sentinel |
| `catalog_admin_app` never holds `BYPASSRLS` | Nothing to bypass — verified by `TestRoles_AppRoleHasNoBYPASSRLS`, not just asserted |
| Optimistic lock version is monotonic and DB-owned | `touch_row()` trigger increments `record_version`; the client never sets it directly |
| Secret material never touches this service beyond three connection strings | `DATABASE_URL`, `MIGRATION_DATABASE_URL`, `VALKEY_URL` — no Keycloak admin credential, no IdP secret (the AL-5 call carries mesh identity headers, not a credential) |

---

## Deployment

### Container image

Single binary (`bin/catalog-admin-config`), one process, no second process to give a background
job to (there is nothing here to reconcile; the `platform-audit` Runner is an in-process goroutine). Distroless final stage (`Dockerfile`, non-root UID
65532), same base-image-pinning convention as `iam-org-membership`. `docker-compose.yml` is
local-dev-only: Postgres + Valkey + Floci (`floci/floci:2.6.0-compat` — SNS/SQS emulator for the
`iam-catalog-events` topic, the `catalog-orgm-q`/`catalog-groupmap-q` queues, and the
`iam-catalog-events` Glue registry with `DepartmentCatalogChanged` registered).
No PgBouncer — `PG_BOUNCER_MODE=false` in local dev. `scripts/init-floci.sh` provisions the full
topology on container start via Floci's ready-hook mount.

### Helm chart

`deploy/helm/` renders one `Deployment` — no `CronJob` template, unlike `iam-org-membership`'s
seven. HPA: `minReplicas: 2` / `maxReplicas: 4`, CPU 70% / memory 75% (no custom RPS metric —
checked directly against `iam-user-profile`'s own `prometheus-adapter-rule.yaml` and found this
service's read-heavy/write-rare MVP scale doesn't warrant one). PDB `minAvailable: 1`.
`terminationGracePeriodSeconds: 55` (5s `SHUTDOWN_DELAY` — the app keeps serving while the
endpoint removal propagates, since the distroless image has no `sleep` for a `preStop` hook — then
the 30s API drain, then the 10s metrics shutdown in parallel with the audit Runner's `Stop`
(`AUDIT_LOG_TIMEOUT` + 5s, 10–15s), + 5s for the tracer/logger flush; no event outbox to drain, unlike `iam-org-membership`'s 75s).
`GOMEMLIMIT: 230MiB`, ~90% of the 256Mi limit. A writable `/tmp` `emptyDir` is mounted despite
`readOnlyRootFilesystem: true`, since anything in the process or its dependencies that assumes a
writable temp dir would otherwise fail at the syscall. NetworkPolicy admits the API port from the ingress
controller's namespace and the named callers in `networkPolicy.internalCallers` (org-membership,
group-mapping, audit-log, delegation by `app.kubernetes.io/name` — not the whole namespace, since roles are
trusted gateway headers), plus an `observability`-namespace `prometheus` scrape on the metrics port.
`serviceAccount.name` is set explicitly to `iam-catalog-admin`: Audit Log admits AL-5 callers by
mesh principal, so a name derived from a `fullnameOverride` would get `403` on every call. The
chart also renders `platform-audit`'s alert rules (`templates/prometheusrule-platform-audit.yaml`).
Egress to another IAM service exists only for Audit Log (`networkPolicy.auditLogEgress`, port
8080), rendered only when `env.AUDIT_LOG_BASE_URL` is set (the chart default, `http://iam-audit-log.iam.svc.cluster.local:8080`);
Audit Log shares this namespace, so the peer has no `namespaceSelector` (same namespace only) and an empty `podSelector` until Audit Log's pod labels are published.

### Migration safety

Since this service had never been deployed, its original schema was consolidated into one
`000001_init_schema` migration rather than an incremental history with dead expand/contract steps
to carry forward. PR #36 folded the former `000002`/`000003` into it, so it is the only migration; a
database stamped at version 2 or 3 fails startup with `ErrVersionNotInSource` and is recreated.
Startup runs `postgres.MigrateSchema`: the domain migrations, then `AdoptAuditOutbox` on the
migrator DSN — `auditoutbox.AdoptAsBuilt(AsBuiltCatalogAdmin)` converts the as-built table to
`platform-audit`'s shape, then `auditoutbox.ApplySchema` applies the library's own migrations
(tracked in `platform_audit_schema_migrations`). This release is the expand: a compatibility
trigger keeps an older pod's inserts valid during rollout or rollback, and the library schema
holds at version 1 until the next release runs `auditoutbox.FinishAdoption`.
`MIGRATION_DATABASE_URL` (a direct, non-PgBouncer DSN) is required whenever `PG_BOUNCER_MODE=true`,
because the migration runner's `pg_advisory_lock` is session-scoped and breaks under transaction
pooling. `MigrateSchema` runs under its own 60s timeout (not the process's unbounded background
context) so a wedged advisory lock from a prior crashed pod fails fast with a diagnosable log line
rather than hanging until Kubernetes' startup-probe budget eventually kills the pod.

---

## Testing strategy

See the root `README.md`'s **Testing** section for the full breakdown and how to run each tier.
In one line: `test/unit` (fakes, no I/O) → `internal/**/*_test.go` (white-box, same tiers) →
`test/postgres` (real Postgres, doubles as the migration test) → `test/integration` (floci Glue +
SNS + SQS) → `test/e2e` (real Postgres + real Valkey + the actual production router, driven over
`net/http`) → `test/e2ebinary` (the real compiled binary against the docker-compose stack and a
fake Audit Log — the only tier that runs `main()`, CI's parallel `e2e-binary` job). Every test in the Postgres and e2e
tiers calls `t.Parallel()` (except the three platform-audit Runner tests — `TestAudit_DeliveryEndToEnd`,
`TestAudit_AsBuiltAdoption`, `TestAudit_AdminTool` — since only one Runner may run per process) — each
already provisions its own fully isolated container, so
concurrent execution is safe and turns the per-test container-boot cost from a serial tax into a
parallel one (measured ~4x wall-time improvement on a 10-CPU box).

Coverage is measured over `./internal/...,./pkg/...` via `make cover-func`/`make cover`, merged
across all tiers (`scripts/merge_coverage.py`, max-count strategy — a Postgres-only file
only shows real coverage once `test/postgres`'s profile is merged with `test/unit`'s).
`.github/scripts/coverage-gate.sh` enforces **≥ 98%**, `validate-test.yml`'s `Coverage threshold
gate` step pins that number explicitly — last measured at 99.9% merged across all four tiers
(`.coverage/{unit,postgres,integration,e2e}.out`, 2026-10-04). `make metrics-lint` adds
platform-gincommon's `metricslint` on the production scrape, the metric-inventory drift check and
the alert-runbook link check.

---

## Consumer conformance checklist

Before a downstream service integrates against `GET /api/v1/internal/departments` (CAT-I1) or
`GET /api/v1/internal/plans` (CAT-I2), verify the following. Both of this service's real consumers
today — Core Org & Membership and the Group Mapping Service — already conform to this shape;
listed here so a third consumer (or a future refactor of either existing one) has something to
check itself against.

**Transport**
- [ ] Call over the mesh only — mTLS, `iam-system` role header, reachable via NetworkPolicy. There
      is no public route to either endpoint and none is planned.
- [ ] Budget ≤30ms p99 for the call itself — both endpoints are a single unindexed `SELECT *` with
      no joins, behind this service's own 60s `cat:*` cache.

**Caching (the caller's own responsibility, not this service's)**
- [ ] Maintain a primary cache key (`om:departments`/`om:plans`-style) with a TTL sized to the
      catalog's actual change rate — 600s is what both existing consumers use, matched to
      "operator-driven, rare" writes, not a hard requirement this service enforces.
- [ ] Maintain a longer-TTL stale-if-error fallback key (24h), served only when the primary key
      has expired **and** the live call to this service fails — this is what converts "this
      service is down and my cache just expired" from a hard failure into a serve-stale-with-a-
      logged-warning outcome (CAT-D4).
- [ ] Never treat a `200` response's `record_version`/`record_versions` field as anything other
      than "was my cached copy stale" — it is not a lock token from the caller's perspective, only
      from this service's own write path.

**Correctness**
- [ ] Treat every field in the response as read-only — neither endpoint accepts a write, and there
      is no PATCH-through-cache pattern to reason about.
- [ ] Do not gate the I-8-equivalent hot-path read on either call — both existing consumers
      consult their own cached copy at the projection layer, never inside a request-path join;
      a new consumer should follow the same pattern rather than introducing a new synchronous
      dependency on this service's own tightest-latency assumption (≤30ms) becoming load-bearing
      for something hotter than an admin/JIT write.

**Observability**
- [ ] Alert on your own cache-miss rate and stale-if-error activation count — this service's own
      dashboards cannot see either signal (see "Observability stack" above); a consumer that
      doesn't watch its own cache health has no way to know it's degraded until a downstream
      symptom appears.

---

## Schema lifecycle

`DepartmentCatalogChanged` follows the same schema lifecycle as every IAM event:

- **Source of truth:** `api/asyncapi.yaml` (embedded via `api/embed.go`, served at
  `GET /asyncapi.yaml`). Its `DepartmentCatalogChangedPayload` is the `data` object.
- **Derived schema:** `schema-gov extract` derives
  `internal/adapter/outbound/events/schemas/department_catalog_changed.json` (OPEN). CI fails on
  drift (`extract --check`).
- **Registration:** `.github/workflows/schema-registry.yml` validates, diffs and registers it into
  the single-producer `iam-catalog-events` Glue registry. The binary embeds the same file, validates
  every payload against it, and resolves its Glue version by definition at startup.
- **Local commands:** `make schema-validate`, `make schema-register` and `make schema-verify`
  (pre-deploy: definition registered + `AVAILABLE`).

Schema evolution follows the platform-events forward-compatibility convention: consumers must
tolerate additional properties. `change_type` (`created` / `renamed` / `retired`) is the discriminator field
downstream consumers may use to decide how to react, though a plain cache clear on any `change_type`
is always safe. No schema-gov gate exists for this event — a breaking change (removing a required
field, changing a field type) requires coordinated consumer updates before the producer deploys.

---

## Threat model

STRIDE analysis of `iam-catalog-admin`. Every row is grounded in a real mechanism in this repo,
scaled to a service with no tenant data, no tenant PII (the only personal data is the acting
operator's user ID/IP/user agent in an audit entry awaiting delivery), and no cross-service outbound
call on the request path (its one outbound call, Audit Log AL-5, is background-only).

| STRIDE | Threat | Component | Mitigation |
|--------|--------|-----------|------------|
| **Spoofing** | A forged caller reaches `/api/v1/internal/*` and reads the full catalog, or spoofs the `iam-system` principal | HTTP inbound (`RequireSystemRole`) | Mesh mTLS + NetworkPolicy is the primary boundary (no public route to `/internal/*`; the API port admits only the gateway namespace and the named callers in `networkPolicy.internalCallers`, not every pod in the namespace); `RequireSystemRole` plus an in-handler `requireSystem` re-check is defense-in-depth — but since the catalog is global reference data with no confidentiality requirement, the actual harm ceiling of a bypass is low compared to a tenant-scoped IAM service |
| **Spoofing** | A gateway-injected identity header is forged to impersonate an operator | `IdentityBridgeMiddleware` / `RequireOperatorRole` | The gateway strips client-supplied identity headers before mesh entry, and the NetworkPolicy limits which in-cluster pods can send them at all; operator routes refuse the `iam-system` service identity, so a write can never be audited without an actor. This service validates header shape and role membership but does not itself re-authenticate — a compromised gateway is out of this service's blast-radius control, consistent with the platform-wide mesh-mTLS model |
| **Tampering** | A write updates a row concurrently with another, silently discarding one change | `record_version` optimistic locking | `UPDATE ... WHERE record_version=$N` returns 0 rows on a stale write → `409 optimistic_lock_conflict`, never a silent last-write-wins |
| **Tampering** | A system department's `code`/`name`/lifecycle state is mutated outside its immutability contract | DB triggers + service-layer checks | `prevent_department_code_change`/`prevent_system_department_name_change` triggers plus `chk_system_department_active` CHECK are DB-level backstops for the same rule the handler already enforces at the request-shape level (raw-JSON pre-check on `code`/`is_system`) |
| **Repudiation** | An operator write with no auditable actor | CAT-1/CAT-2/CAT-5 writes | Every CAT-1/CAT-2/CAT-5 write enqueues an audit entry (actor, IP, user agent, trace ID, before/after diff) in its own transaction, delivered to the Audit Log Service's AL-5 ingest by the background `platform-audit` Runner (CAT-D14, CAT-Q7 resolved) — a committed write can't lose its entry, and a permanently rejected one raises `IAMCatalogAdminAuditEntriesRejected`. Structured request logging (`gincommon.ObservabilityMiddlewares`, `trace_id`/`request_id`/the operator's `sub`) remains alongside it |
| **Information Disclosure** | Cache poisoning — a compromised `cat:departments`/`cat:plans` entry serves fabricated data | Valkey (`cat:*`) | Advisory-only (CAT-FAIL-1): every consumer already treats this service's data as a cached snapshot bounded by TTL, and a fabricated cache entry here would propagate no further than any other stale-data scenario this service's design already tolerates |
| **Information Disclosure** | Neither catalog table holds PII, so there is no cross-tenant or cross-user leakage surface there | N/A / `pending_audit_entries` | Confirmed structurally: neither `departments` nor `plans` carries a `tenant_id` or a `user_id` column. The one exception is transient: an undelivered `pending_audit_entries` row carries the operator's user ID, IP and user agent (LLD §15.1), deleted once Audit Log accepts it |
| **Denial of Service** | A caller floods CAT-1/CAT-2/CAT-5 writes | `RequireOperatorRole` + the platform's rate limiting upstream | Writes are operator-only and rare by design; a sustained nonzero `iam_catalog_admin_optimistic_lock_conflicts_total` rate is itself the early-warning signal for this pattern (LLD §9.1) |
| **Denial of Service** | A slow/hung query holds a pool connection for the full HTTP deadline | `PG_STATEMENT_TIMEOUT` / `PG_LOCK_TIMEOUT` | pgcommon applies both with `SET LOCAL` on every transaction (PgBouncer-safe); a timeout releases the connection and answers `503 db_unavailable` |
| **Denial of Service** | A hung SNS publish holds every department write | `notify` (`eventPublishTimeout`) | The publish is capped at 3 s after the commit; a failure is logged and the write still succeeds |
| **Denial of Service** | A sustained Valkey outage silently amplifies load onto Postgres with no external signal | `/readyz` checks Valkey independently (CAT-D11) | `/readyz` fails fast on a Valkey-only outage, pulling the pod from rotation before every cache miss compounds DB load platform-wide — an explicit, documented trade-off against the "cache is advisory" framing elsewhere |
| **Elevation of Privilege** | An authenticated caller without the `platform_operator` role reaches a write endpoint | `RequireOperatorRole` + in-handler `requireOperator` re-check | Every write route is gated twice — at the route-group middleware level and again inside the handler — so a route registered under the wrong group would still be caught by the second check |

**Out of scope (platform controls):** JWT issuance, MFA credential validation, Keycloak session
management — owned by Keycloak itself and by Realm Provisioner administratively. Per-tenant
entitlement override and the I-8 merge — owned by Core Org & Membership. AWS account-level IAM,
VPC, and NetworkPolicy enforcement — owned by platform infrastructure.

---

## Developer tools

This service exposes an interactive Swagger UI (9 endpoints — small enough that a hand-maintained
`README.md` API table would also work, but the fleet-wide convention is Swagger for every service
with a REST surface).

| Handler | Route | Gating | Purpose |
|---|---|---|---|
| `ginSwagger.WrapHandler` (custom BCBP theme override) | `GET /swagger/*any` | `DocsConfig.active()` | Interactive Swagger UI, generated from handler annotations via `make swag` |

`DocsConfig.active()` is `Environment != "prod" || Enabled` — the docs surface is always
mounted outside production, and in production is opt-in via `DOCS_ENABLED`. When mounted in
production **and** `DOCS_AUTH_TOKEN` is set, the route is wrapped in a constant-time bearer-token
check (`crypto/subtle.ConstantTimeCompare`); outside production, or with no token configured,
there is no auth gate. The route gets `X-Frame-Options: DENY`, `X-Content-Type-Options: nosniff`,
and a `Content-Security-Policy` header regardless of environment.

`docs/swagger/swagger.yaml`/`swagger.json`/`docs.go` are generated by `make swag` from handler
`@Summary`/`@Router` annotations, not hand-authored — `make swag-check`, wired into
`validate-test.yml`, fails a PR that edited a handler without regenerating them (previously
documented as a CI gate but not actually wired into any workflow until this was found and closed).

---

## Session-specific decisions

A small number of judgment calls were made where the LLD was silent on an internals-only detail,
or where a later reconciliation pass changed an earlier decision. Each is recorded in full in the
LLD's own Decision Register (`docs/lld/iam-lld-catalog-admin-config-service.md` §16, CAT-D1–CAT-D15)
— the handful most worth surfacing here:

1. **CAT-D13 — `catalog_admin_request_duration_seconds` converted from a Summary to a Histogram.**
   The original design (v1.6) chose a Summary because the LLD's own metrics bullet named the label
   `quantile`. Reversed after a direct comparison against `iam-org-membership`'s own
   `deploy/monitoring/slo-rules.yml`: a Summary's client-side quantiles can't answer "what fraction
   of requests were under 40ms" or be aggregated across routes with `histogram_quantile()`, both of
   which a genuine error-budget burn-rate SLO needs. Bucket boundaries land exactly on the LLD's own
   SLO thresholds so a burn-rate query's `le` selector is exact, not interpolated.
2. **CAT-D8 — CAT-I1/CAT-I2 keep the `/api/v1` prefix.** The original v1.0/v1.1 design specified a
   prefix-free `/internal/*` mesh-internal namespace; discovered during a code-vs-LLD comparison
   that `iam-org-membership`'s already-built and deployed `CatalogAdminClient` calls
   `/api/v1/internal/departments`/`.../plans` verbatim. Retroactively blessed the shipped path as
   the specification rather than breaking a live, integrated cross-service contract — "mesh-only"
   is an authorization/network property (`iam-system` role + NetworkPolicy), not a URL-namespace
   property, so no isolation guarantee was actually lost.
3. **CAT-D10 — no local stand-in for the Audit Log Service's direct-write contract.** A local
   `audit_log` table was briefly built (v1.9) and then removed (v1.10) after discovering that no
   LLD on the platform — including `iam-org-membership`'s own, checked directly — specifies how a
   service actually performs a "direct audit write." Building a one-off table against no known
   contract risked being the wrong shape once the real one is specified; this document's job is to
   describe what's actually integrated, not paper over a platform-wide gap. **Followed up by
   CAT-D14 (v1.40):** once Audit Log specified AL-5, CAT-1/2/5 were integrated against
   it. The rejection of a local audit *store* still stands — `pending_audit_entries` is a delivery
   buffer whose rows are deleted on delivery, with Audit Log as the system of record.
4. **A migration-DSN bug, found by a fresh production-readiness review, not by the original design.**
   `ApplyStatementTimeout` unconditionally appended `&options=...` to any DSN, which is safe for the
   app DSN (always built by `pgcommon.ConfigFromEnv` with `?sslmode=...` already present) but not
   for `MigrationDSNFromEnv()`'s raw `MIGRATION_DATABASE_URL`, which an operator could plausibly set
   with no query string at all — producing a malformed `...db&options=...` DSN that would have
   broken migrations at startup. Fixed to pick `?` vs `&` based on whether the DSN already has a
   query string; the exact untested failure case now has a dedicated regression test.
   **Superseded (LLD v1.54):** `ApplyStatementTimeout` was removed altogether. platform-pgcommon v2
   applies `PG_STATEMENT_TIMEOUT`/`PG_LOCK_TIMEOUT` itself with `SET LOCAL` per transaction, so the
   DSN carries no timeout and migrations are no longer capped by it.
5. **Two dead-code removals found the same review pass.** `DepartmentRepository.FindByCode` was
   fully implemented and tested but never called by any use case (departments are looked up by ID,
   never by code, in every real endpoint) — deleted from the port, the adapter, and every fake.
   Separately, `deptUpdateFromTx`/`planUpdateFromTx` existed with their own dedicated white-box
   tests while `Update()` duplicated the same logic inline — the tested path and the shipped path
   had silently diverged. `Update()` now delegates to the tested function directly.

---

## Documentation assets

Architecture diagrams live as standalone Mermaid source files under `docs/architecture/mermaid/`
and are embedded into this document as fenced code blocks; each section above carries a
`> Source:` link back to its `.mmd` file. Keep both in sync by hand when either changes — there is
no automated sync script for a repo this size. `api/asyncapi.yaml` is embedded into the binary
via `api/embed.go` and served unauthenticated at `GET /asyncapi.yaml` (raw) and `GET /asyncapi`
(HTML viewer); the derived `internal/adapter/outbound/events/schemas/*.json` is regenerated with
`make extract-schemas`, and CI's `schema-gov extract --check` fails on drift (see "Schema
lifecycle").

> Source: [`docs/architecture/README.md`](docs/architecture/README.md)

| Document | Description |
|----------|-------------|
| [`.claude/CLAUDE.md`](.claude/CLAUDE.md) | Directory tree, shared library integration, dependency rules, key files |
| [`.claude/database.md`](.claude/database.md) | Tables, roles/grants, migrations, triggers |
| [`.claude/api-and-events.md`](.claude/api-and-events.md) | Endpoints, cache keys, `DepartmentCatalogChanged` SNS event contract |
| [`.claude/flows-and-concurrency.md`](.claude/flows-and-concurrency.md) | Write flows, optimistic locking, the Wave-1 migration history |
| [`.claude/operations.md`](.claude/operations.md) | Security, observability, configuration, CI/CD |
| [`.claude/development-guide.md`](.claude/development-guide.md) | Design decisions, extending, workflow, troubleshooting, error codes |
| [`docs/architecture/README.md`](docs/architecture/README.md) | Standalone Mermaid diagram set index (the `.mmd` files embedded above) |
| [`docs/lld/iam-lld-catalog-admin-config-service.md`](docs/lld/iam-lld-catalog-admin-config-service.md) | Full LLD (v1.60) — §16 Decision Register + open-question sign-off register, §17 error taxonomy, §19 migration strategy |
| [`docs/observability/`](docs/observability/README.md) | Observability Standard implementation (identity, tiers, CI checks, SLOs), generated metric inventory, renamed metrics, one runbook per alert |
| [`README.md`](README.md) | API overview, local dev, environment variables |
| [`CACHE_DESIGN.md`](CACHE_DESIGN.md) | Cache keys, TTLs, invalidation |

Render a diagram locally: open any `.mmd` file in a Mermaid-aware IDE (VS Code + Mermaid Preview,
IntelliJ + Mermaid plugin) or paste into [mermaid.live](https://mermaid.live).
