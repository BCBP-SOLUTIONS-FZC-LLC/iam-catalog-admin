# API Contract

**All routes under `/api/v1`.** No `/api/v2` yet.

**Three route classes, all under the same `/api/v1` prefix** (CAT-D8 — internal routes are
mesh-only by *auth*, not by URL namespace; the original v1.0/v1.1 LLD spec of a prefix-free
`/internal/*` namespace was never built and is retroactively superseded):

- **Public routes** (`GET /api/v1/departments[/:id]`) — any authenticated caller, no
  `platform_operator` requirement (CAT-6/CAT-7).
- **Operator routes** (`/api/v1/operator/...`) — `platform_operator` role required (CAT-1
  through CAT-5), with a real user identity: the `iam-system` service identity is refused (403).
  CAT-1/CAT-2 validate department `code` (`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`) and `name`, CAT-5
  `display_name` (trimmed, ≤ 200 characters, no control characters).
- **Internal routes** (`/api/v1/internal/...`) — `iam-system` OR `commercial-system` role required
  (CAT-I1 is `iam-system` only; CAT-I2/CAT-I2a admit both — CD-19). Mesh-only; the NetworkPolicy
  admits only `networkPolicy.internalCallers` (plus `commercialCallers` for the plan routes).
  `iam-org-membership`'s already-built `CatalogAdminClient` calls these paths verbatim — changing
  the route now would be a breaking cross-repo contract change.
- **Tenant routes** (`/api/v1/tenants/:id/roles`) — `tenant_admin` or `tenant_owner` role required,
  AND the JWT's `x-tenant-id` must match the path `:id` parameter (enforced at the route-group
  middleware AND re-checked inside every handler — the AUTH-6 defense-in-depth pattern).
  `iam-system` and `commercial-system` service identities are explicitly rejected (403) even if
  they carry a tenant role — mirroring the operator route guard — so no role write can be audited
  without a human actor. The routes serve the ADR-0009 role catalog: CAT-R1 (create custom role),
  CAT-R2 (list platform defaults + tenant's custom roles), CAT-R3 (update/retire role), CAT-R4
  (always-405; retire via is_active=false).

**Identity model:**
- Trusts `x-user-id`, `x-tenant-id`, `x-tenant-roles` headers (injected by the gateway after JWT
  validation, or by the mesh for internal calls). No JWT parsing in this service.
- `x-tenant-id` is required and 401-enforced on **every** route (`IdentityBridgeMiddleware`) even
  though this service has no tenant concept and never reads the parsed value again after parsing
  (CAT-D12) — kept for platform-wide header-contract uniformity; the gateway injects it
  regardless of which backend is being called. It is also logged, unredacted, as `tenant_id` on
  every request line (LLD §13.3, corrected v1.23 — previously this doc claimed the opposite).
- `IdentityBridgeMiddleware` does the identity-**parsing** half only — there is no RLS/tenant-GUC
  half to bridge, unlike `iam-org-membership`'s `GUCBridgeMiddleware` (neither `departments` nor
  `plans` carries a `tenant_id` column at all).
- Every write endpoint re-checks its required role **inside the handler** in addition to the
  route-group middleware (`requireOperator`/`requireSystem` — defense-in-depth, mirrors O&M's
  AUTH-6 pattern).

**Content-Type enforcement:** `RequireJSONContentType()` runs on the `/api/v1` group. Any
POST/PUT/PATCH with a non-empty body must declare `Content-Type: application/json` or the request
is rejected with **415 `unsupported_media_type`** before the handler runs. GET/DELETE and
empty-body requests bypass.

**Body size cap:** 1 MB, enforced twice — a `Content-Length` pre-check (immediate
**413 `request_entity_too_large`**) and `http.MaxBytesReader` as a second line of defence for
chunked requests without a declared length.

**405 handling:** Gin's `HandleMethodNotAllowed` is enabled and its default empty-body handler is
overridden to return the standard JSON error envelope (`405 method_not_allowed`) with the `Allow`
header preserved. This is the same wire shape CAT-3 (below) uses, just with a wider trigger
surface — any route hit with a disallowed verb, not only `DELETE /operator/departments/:id`.

**Key endpoints (16 active API + 4 infra):**

| ID | Method | Path | Auth | Notes |
|---|---|---|---|---|
| CAT-6a | `GET` | `/operator/departments` | `platform_operator` | Operator-console department list (v1.64): same body as CAT-6, retired included, `active_only=true` optional, `record_version` per item. CAT-6 itself is outside `/operator/*`, which is the only prefix an operator token is admitted on. |
| CAT-1 | `POST` | `/operator/departments` | `platform_operator` | Create a department. `code`/`name` required; `is_system` optional (default `false`). |
| CAT-2 | `PATCH` | `/operator/departments/:id` | `platform_operator` | Rename and/or retire (`name`/`is_active`); `code`/`is_system` rejected in the body with `422 field_immutable`. Optimistic-locked on `record_version` (must be ≥ 1; `0` returns `400 validation_error`). |
| CAT-3 | `DELETE` | `/operator/departments/:id` | `platform_operator` | **Always `405`** — hard delete is blocked forever; retire via CAT-2 `is_active=false` instead (D-4/OP-3). |
| CAT-4 | `GET` | `/operator/plans` / `/operator/plans/:code` | `platform_operator` | List or single-tier read. `:code` must be `starter`/`pro`/`enterprise`, else `404 plan_not_found`. Each plan carries `audit_query_window_days` (CAT-D15). |
| CAT-5 | `PATCH` | `/operator/plans/:code` | `platform_operator` | PATCH-only (PLAN-4) — no create/delete, the tier set is fixed to the `tenant_plan` ENUM. Optimistic-locked on `record_version` (must be ≥ 1). `audit_query_window_days` is editable (≥ 1, else `400 validation_error`). |
| CAT-6 | `GET` | `/departments` | any authenticated caller | Public catalog listing. `?active_only=true` filters in-memory after the cache read. |
| CAT-7 | `GET` | `/departments/:id` | any authenticated caller | Public single-department read. Not cache-fronted. |
| CAT-I1 | `GET` | `/internal/departments` | mesh-only (`iam-system`) | Bulk read for Core's `om:departments` / Group Mapping's `gm:departments` cache population. |
| CAT-I2 | `GET` | `/internal/plans` | mesh-only (`iam-system` + `commercial-system`, CD-19) | Bulk read for Core's `om:plans` cache population, and Audit Log's source for `audit_query_window_days` (CAT-D15). Entitlements uses this to prime its plan cache. |
| CAT-I2a | `GET` | `/internal/plans/:code` | mesh-only (`iam-system` + `commercial-system`, CD-19) | Single-plan read; called by Entitlements' `CatalogService.RefreshPlan` on individual cache-miss. Same `PlanResponse` shape as one item in the CAT-I2 bulk list. `404` for unrecognised `code`. |
| CAT-R1 | `POST` | `/tenants/:id/roles` | `tenant_admin` or `tenant_owner` (JWT tenant matches path) | Create a custom role for the tenant. `name` must match `^[a-z0-9_]{1,64}$`; `"member"` and any platform-default name return `400`/`409`. |
| CAT-R2 | `GET` | `/tenants/:id/roles` | `tenant_admin` or `tenant_owner` (JWT tenant matches path) | List platform defaults + this tenant's custom roles. `is_assignable=false` on `member`. |
| CAT-R3 | `PATCH` | `/tenants/:id/roles/:role_id` | `tenant_admin` or `tenant_owner` (JWT tenant matches path) | Update `display_name`, `requires_mfa`, or `is_active`. Platform defaults: only `display_name` changeable; `requires_mfa`/`is_active` are locked (`422 platform_role_field_locked`). Custom roles: all three. No `record_version` — roles use last-write-wins. |
| CAT-R4 | `DELETE` | `/tenants/:id/roles/:role_id` | `tenant_admin` or `tenant_owner` | **Always `405`** — retire via CAT-R3 `is_active=false` instead. |
| CAT-I3 | `GET` | `/internal/roles` and `/internal/roles/:role_id` | mesh-only (`iam-system`) | Bulk or single role read. `?tenant_id=<uuid>` returns platform defaults + that tenant's custom roles; omit for platform defaults only. Consumed by iam-org-membership (`om:roles`), iam-group-mapping (`gm:roles`), iam-realm-provisioner. `commercial-system` is NOT admitted (unlike CAT-I2). |
| — | `GET` | `/asyncapi` | none (infra) | BCBP-themed interactive HTML event catalog viewer (`asyncapi_handler.go`). Not gated by `DOCS_ENABLED`. |
| — | `GET` | `/asyncapi.yaml` | none (infra) | Raw embedded AsyncAPI 3.0 YAML contract. Not gated by `DOCS_ENABLED`. |
| — | `GET` | `/healthz` | none (infra) | Liveness probe — always `200 {"status":"ok"}`. |
| — | `GET` | `/readyz` | none (infra) | Readiness — Postgres + Valkey both checked; `503` if either fails. |

Both internal endpoints are **read-only, side-effect-free, and idempotent** by construction — no
ordering, retry, or idempotency-key concern on either.

**CAT-I1 response shape:**
```jsonc
{
  "departments": [
    { "id": "uuid", "code": "ENGINEERING", "name": "Engineering", "is_system": true, "is_active": true, "record_version": 3 }
  ],
  "as_of": "2026-08-13T10:00:00Z"
}
```

**CAT-I2 response shape** — reuses `PlanResponse` per item *and* carries a top-level
`record_versions` map (so a consumer can check "is my cached copy of tier X stale" in one lookup
without scanning `plans[]` first — redundant with the per-item field but harmless).
`audit_query_window_days` (CAT-D15, migration `000001`) is read by the Audit Log Service; Core
ignores it — its `catalogadmin` client decodes with a plain `json.NewDecoder(...).Decode`, no
`DisallowUnknownFields`, so the additive field is backward-compatible:
```jsonc
{
  "plans": [
    { "code": "starter", "display_name": "Starter", "workflow_template_limit": 5, "tender_limit": 10,
      "trial_duration_days": 30, "sso_enabled": false, "custom_branding": "none",
      "audit_query_window_days": 365, "feature_set": {}, "record_version": 3 }
  ],
  "record_versions": { "starter": 3, "pro": 2, "enterprise": 5 }
}
```

**Error envelope shape (LLD §20):** every 4xx/5xx response uses a flat JSON shape shared with
every other IAM service:

```jsonc
{
  "error":      "system_department_cannot_be_retired",
  "code":       "system_department_cannot_be_retired",
  "status":     422,
  "message":    "system department cannot be retired",
  "trace_id":   "4bf92f3577b34da6a3ce929d0e0e4736",
  "request_id": "req_01hz..."
}
```

There is deliberately **no nested `details` field** — an earlier revision had `Details
[]ValidationError` that Swagger advertised but no code path ever populated (removed). Some codes
carry **extra top-level fields**, merged flat by `errorResponseWithDetails`
(`internal/adapter/inbound/http/middleware.go`) from a handler/service's
`domain.DomainError.WithDetails(map[string]any{...})` call — e.g. `optimistic_lock_conflict` adds
`record_version`, `field_immutable`/`system_name_immutable` add `field`,
`invalid_feature_value` adds `key`. See [development-guide.md](development-guide.md#appendix--error-codes)
for the full table. ADR-0009 role errors:

| Code | HTTP | Constant | Description |
|---|---|---|---|
| `role-not-found` | 404 | `ROLE_NOT_FOUND` | The role UUID is unknown or belongs to a different tenant (tenant isolation hides other tenants' custom roles as 404) |
| `platform-role-field-locked` | 422 | `PLATFORM_ROLE_FIELD_LOCKED` | Attempted to change `requires_mfa` or `is_active` on a platform-default role |

`error` and `code` always carry the same value, **including when a handler overrides `code` with a
more specific sub-code** (`invalid_uuid` over `validation_error`, `duplicate_code` over
`conflict`) — fixed at the shared `errorResponseWithDetails` builder (CAT-D9), not per call site,
so the guarantee holds for every current and future sub-code.

**Concurrency:** every mutable response includes `record_version`. `PATCH` uses optimistic locking
— a version mismatch (row exists but a different `record_version`) returns `409
optimistic_lock_conflict` with the row's actual current value in the `record_version` field, so a
client can retry without a second round-trip. `record_version` is a monotonic counter bumped by
the `touch_row()` DB trigger, not a timestamp.

**Roles use last-write-wins** — the `roles` table has no `record_version` column (roles do not support optimistic locking). CAT-R3 `PATCH` succeeds against the current row state; callers should not expect a version field in the response or send one in the request. The `FOR UPDATE` lock inside `RoleRepository.Update` serializes concurrent writes to the same role within a single node's transaction; the `wasRetired` bool returned by the repo (computed from the locked pre-image) ensures the SNS event type always matches the audit entry even under concurrent updates.

# Caching

**Cache:** Valkey (Redis-compatible) via `go-redis/v9`. **Advisory-only** (LLD §8, CAT-FAIL-1):
every miss, timeout, or outage falls through to Postgres, which is the sole source of truth. A
`nil` `port.Cache` is a valid configuration.

| Key | Value | TTL | Invalidated by |
|-----|-------|-----|-----------------|
| `cat:departments` | Full department catalog (JSON array, unfiltered — `active_only` applied in-memory after the read) | 60 s (`CATALOG_TTL_SECONDS`, default 60) | Any successful CAT-1 or CAT-2 write |
| `cat:plans` | Full plan catalog (JSON array) | 60 s | Any successful CAT-5 write |
| — | Roles are **not cached** at this service — `RoleService` is the source of truth (downstream services cache CAT-I3 results in `om:roles`/`gm:roles` with their own 600 s TTL). `RoleCatalogChanged` events (not cache keys) are the cache-invalidation signal. |

Both keys cache the **whole catalog** as a single JSON blob shared by the public list, the
operator list, and the internal bulk read — there is no per-`active_only` or per-row cache
variant, keeping invalidation to exactly one key per table. Single-row reads (CAT-7, CAT-4's
`:code` read) are **not** cache-fronted — they go straight to Postgres (LLD §8 only names
whole-catalog keys).

**Read-through algorithm** (`department_service.go`'s `listAllCached`, `plan_service.go`'s
`List`):
```
GET cat:<table>
  hit  → unmarshal and return
  miss → SELECT * FROM <table> ORDER BY code
         → marshal + SET cat:<table> with jittered-free 60s TTL
         → return
```

**Invalidation:** `DELETE cat:<table>` runs **post-commit**, after a successful CAT-1/CAT-2/CAT-5
write. A `DELETE` failure is logged (`internal/adapter/outbound/valkey/cache.go`) but never fails
the write — the stale entry self-heals within its own 60 s TTL (CAT-FAIL-1).

**`/readyz` fails on a Valkey-only outage** even though the cache is "advisory" per-request
(CAT-D11) — `router.go`'s `readyz` checks `cache.Health(ctx)` independently of Postgres and
returns `503` if it fails, pulling the pod out of rotation even while Postgres is fully healthy.
This is a deliberate trade-off: without it, every request would silently fall through to Postgres
for the outage's duration, amplifying DB load with no external signal until Postgres itself
buckles.

**Consumer-side caches** (owned by Core Org & Membership and the Group Mapping Service — **not**
implemented in this repository; documented here only for the full propagation picture):

| Key | Owner | TTL | Populated from |
|---|---|---|---|
| `om:departments` | Core | 600 s | CAT-I1 |
| `om:plans` | Core | 600 s | CAT-I2 |
| `gm:departments` | Group Mapping Service | 600 s | CAT-I1 |
| `om:departments:stale` / `om:plans:stale` / `gm:departments:stale` | same as above | 24 h | Refreshed opportunistically on every successful CAT-I1/CAT-I2 call; served **only** when the primary key has expired **and** the live call to this service fails |
| `om:roles` | Core | 600 s | CAT-I3 |
| `gm:roles` | Group Mapping | 600 s | CAT-I3 |

**Cross-service propagation — Gap-12 fix and om:plans gap applied, infra pending:**
When `CATALOG_SNS_TOPIC_ARN` is set and the SNS/SQS infra is provisioned:
- CAT-1/CAT-2 writes publish `DepartmentCatalogChanged` → consumers clear `om:departments`/`gm:departments` immediately
- CAT-5 writes publish `PlanCatalogChanged` → consumers clear `om:plans` immediately

Until infra is provisioned (noop mode), propagation is TTL-only: 600 s worst case for consumer
caches, or up to 24 h under the stale-if-error fallback. See `CACHE_DESIGN.md` and
`deploy/messaging/README.md`.

# Events

## Outbound — `DepartmentCatalogChanged` and `PlanCatalogChanged`

This service **publishes two event types** when `CATALOG_SNS_TOPIC_ARN` is set. Both use the same
SNS topic (`iam-catalog-events`) but separate publishers so SQS filter policies can route each to
its own queue via the `EventType` MessageAttribute. Both are best-effort, fire-and-forget; publish
failures are logged (via `s.logger`) but never fail the HTTP response.

### `DepartmentCatalogChanged`

| Field | Value |
|---|---|
| Event type | `DepartmentCatalogChanged` |
| Publisher | `SNSEventNotifier.deptPublisher` (`internal/adapter/outbound/events/`) |
| SNS topic | `iam-catalog-events` |
| Triggered by | Every successful CAT-1 (create) and CAT-2 (rename / retire / **reactivate**) write |
| Delivery | Best-effort, fire-and-forget, after the commit — detached from the request's cancellation and capped at 3 s; a publish failure is logged (service and publisher) but never fails the HTTP response |
| Fallback | `NoopEventNotifier` when `CATALOG_SNS_TOPIC_ARN` is unset (local dev, pre-infra envs) — cache TTL self-heals within 60s |
| Schema | `internal/adapter/outbound/events/schemas/department_catalog_changed.json` |

**Downstream consumers:**

| Queue | Consumer service | Effect |
|---|---|---|
| `catalog-orgm-q` | `iam-org-membership` | Clears `om:departments` + stale key immediately |
| `catalog-groupmap-q` | `iam-group-mapping` | Clears `gm:departments` + stale key — consumer implemented, awaiting infra (Gap-14) |

**Payload** (Glue-framed, schema OPEN):
```jsonc
{ "department_id": "uuid", "code": "ENGINEERING",
  "change_type": "created" | "renamed" | "retired" | "reactivated" }
```

### `PlanCatalogChanged`

| Field | Value |
|---|---|
| Event type | `PlanCatalogChanged` |
| Publisher | `SNSEventNotifier.planPublisher` (`internal/adapter/outbound/events/`) |
| SNS topic | `iam-catalog-events` |
| Triggered by | Every successful CAT-5 write |
| Schema | `internal/adapter/outbound/events/schemas/plan_catalog_changed.json` |

**Downstream consumers:**

| Queue | Consumer service | Effect |
|---|---|---|
| `catalog-orgm-plans-q` *(not yet provisioned)* | `iam-org-membership` | Will clear `om:plans` + stale key |

**Payload** (Glue-framed, schema OPEN):
```jsonc
{ "code": "starter" | "pro" | "enterprise", "change_type": "updated" }
```

### `RoleCatalogChanged`

- **`RoleCatalogChanged`** (`EventRoleCatalogChanged`, `internal/adapter/outbound/events/sns_notifier.go` → `NotifyRoleChanged`): published after every successful CAT-R1 or CAT-R3 write. Three SQS queues subscribe:
  - `catalog-orgm-q` → iam-org-membership clears `om:roles`
  - `catalog-groupmap-roles-q` → iam-group-mapping clears `gm:roles`
  - `catalog-realm-q` → iam-realm-provisioner updates Keycloak `requires-mfa` realm role (when `requires_mfa` changes on a platform-default role)

  Payload (`schemas/role_catalog_changed.json`, `additionalProperties: true`):
  ```json
  { "role_id": "uuid", "tenant_id": "uuid or null", "name": "director",
    "requires_mfa": true, "is_active": true, "change_type": "created|updated|retired" }
  ```
  `tenant_id` is null for platform-default roles; consumers should propagate null-tenant-id events to all tenants' caches.

### Shared envelope and codec

Both events use the same CloudEvents 1.0 envelope shape:
```jsonc
{
  "id": "uuid-v7",
  "type": "DepartmentCatalogChanged",   // or "PlanCatalogChanged"
  "source": "iam-catalog-admin",
  "specversion": "1.0",
  "time": "...",
  "subject": "departments",             // or "plans"
  "dataschema": "<glue schema version uuid>",
  "data": "<base64: [0x03][0x00][16-byte version uuid] + payload JSON>"
}
```

**Codec:** `ValidatingCodec(GlueCodec)` — payload validated against the embedded schema before
publish; Glue version resolved once at startup by definition (`GetSchemaByDefinition`, must be
`AVAILABLE`, else startup panics). `GLUE_REGISTRY_NAME=iam-catalog-events` is required with
`CATALOG_SNS_TOPIC_ARN` outside dev. The Glue client is built inside the events adapter via
`NewGlueCodecFromEnv`, which resolves region/endpoint from `plateventsconfig.LoadSNS()` — `main.go`
no longer imports raw AWS SDK packages for event wiring.

**Infra status:** SNS topic, SQS queues and Glue registry not yet provisioned. Code complete;
`main.go` auto-selects `SNSEventNotifier` when `CATALOG_SNS_TOPIC_ARN` is set. See
`deploy/messaging/README.md`.

## Inbound — None

- **No inbound SQS consumers.** This service has nothing tenant-scoped to scrub — no `TenantOffboarded`-style subscription, no `processed_events` table.
- **`api/asyncapi.yaml`** documents both `DepartmentCatalogChanged` and `PlanCatalogChanged` event
  contracts (embedded into the binary via `api/embed.go`). Served at `GET /asyncapi.yaml` (raw
  YAML) and `GET /asyncapi` (BCBP-themed interactive HTML viewer). Governed by `platform-schemagov`:
  - `schema-gov extract` derives both schema files; CI's `extract --check` fails on drift.
  - `schema-registry.yml` validates and registers both schemas in `iam-catalog-events`.
  - Events are best-effort cache-invalidation hints; governance covers shape, not delivery.

**Audit (CAT-D14, CAT-Q7 resolved):** every CAT-1/CAT-2/CAT-5 write produces a durable entry in
the Audit Log Service through its AL-5 direct-write ingest (`POST /api/v1/internal/audit-entries`).
These are **not** SNS events — `DepartmentCatalogChanged` above is a cache hint, unrelated to this.

| Write | `entry_type` | `source_event_type` | `target` |
|---|---|---|---|
| CAT-1 create | `config.department.created` | `DepartmentCreated` | `{type: "department", id}` |
| CAT-2 rename/retire | `config.department.updated` | `DepartmentUpdated` | `{type: "department", id}` |
| CAT-5 plan patch | `config.plan.updated` | `PlanUpdated` | `{type: "plan", id: <code>}` |
| CAT-5a trial-profile patch | `config.plan.trial_profile.updated` | `TrialProfileUpdated` | `{type: "plan_trial_profile", id: <code>:<profile>}` |
| CAT-R1 create | `config.role.created` | `RoleCreated` | `{type: "role", id}` |
| CAT-R3 update (non-retire) | `config.role.updated` | `RoleUpdated` | `{type: "role", id}` |
| CAT-R3 retire (`is_active=false`) | `config.role.retired` | `RoleRetired` | `{type: "role", id}` |

`config.plan.trial_profile.updated` is in Audit Log's taxonomy since iam-audit-log v0.2.0
(platform-audit v0.1.2 pins it), so it is no longer declared pending; `RequireKnownTypes` and
`make audit-typecheck` check it like the other three. `config.role.created`, `config.role.updated`,
and `config.role.retired` are in Audit Log's taxonomy (iam-audit-log v0.2.0, platform-audit v0.1.2).

- **Enqueue:** the repository write transaction also inserts a `pending_audit_entries` row through
  `platform-audit`'s `auditoutbox.Enqueuer` (`enqueueAudit`, `postgres/audit_outbox.go`;
  `internal/core/domain/audit.go` builds the entry and its before/after `changes` diff; CAT-5's
  diff covers every plan column, `audit_query_window_days` included, and each `feature_set.<key>`),
  with the pre-image row-locked `FOR UPDATE` in the same transaction. A PATCH
  that changes nothing bumps no `record_version` and records no entry; rejected writes and reads
  record none either. An entry the library rejects as invalid is logged, counted and skipped (the
  write still commits, PA-INV-1); any other DB error rolls the write back.
- **Deliver:** `platform-audit`'s `auditoutbox.Runner` (one per pod, built by `newAuditOutbox` in
  `cmd/catalog-admin-config/audit_delivery.go`) POSTs each row as `iam-system` and deletes it on
  `201`/`200`; `429`/`5xx`/transport errors retry with backoff up to `AUDIT_DELIVERY_BACKOFF_MAX`
  (5m), and the row is parked `failed` after `AUDIT_DELIVERY_MAX_ATTEMPTS` (50); `422
  UNKNOWN_ENTRY_TYPE` (`skew`) and `401`/`403` (`not_admitted`) wait without being parked; any
  other `4xx` parks the row `failed`. Each claim leases its rows (`AUDIT_DELIVERY_CLAIM_LEASE`,
  default max(1m, `AUDIT_LOG_TIMEOUT` + 35s)) so another replica can't re-send one mid-batch.
  `Idempotency-Key` = the row id (`EnqueueConfig.IDFromKey`) = `domain.AuditKey`, i.e.
  `uuidv5(<catalog namespace>, "<departments|plans>:<id or code>:<record_version>:<updated_at µs>")`
  passed verbatim, so retries never double-record, `updated_at` keeps keys unique across a database
  restore, and old and new pods agree on the key during the library rollout.
- **Metadata cap:** `capMetadata` keeps `metadata` within AL-5's 8 KiB limit — an oversized entry
  (e.g. a CAT-5 patch replacing a large `feature_set`) drops its before/after values for
  `truncated: true` + sorted `changed_fields` (or `changed_field_count` if even that is too long),
  instead of being permanently rejected with `422 metadata_too_large`.
- **Tenant:** every entry is global, so `tenant_id`/`x-tenant-id` is Audit Log's platform-scope
  tenant (`audit.PlatformTenantID`, `…00b1`), written at enqueue — there is no tenant variable.
- **Never on the request path:** a down or slow Audit Log never fails or slows a write. With
  `AUDIT_LOG_BASE_URL` unset, delivery is off and entries accumulate durably until it is set.

`pending_audit_entries` is a delivery buffer, not an audit store (CAT-D10's rejection of a local
audit store still stands): rows are deleted on delivery, and Audit Log is the system of record.
See LLD §7.6.1.
