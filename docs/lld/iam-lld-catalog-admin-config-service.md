# Catalog / Admin Config Service — Low-Level Design

## Tender Management SaaS Platform — IAM Subsystem

| Field | Value |
|---|---|
| Document Type | Low-Level Design (LLD) |
| Service | Catalog / Admin Config Service (`catalog-admin-config`) |
| Parent decision | ADR-0007 (Option B), extracted from `org_membership_lld_5.md` |
| Subsystem | Identity & Access Management |
| Wave | 1 of 3 (lowest risk, first to ship) |
| Version | 1.66 |
| Date | 2026-12-23 |
| Status | Approved for implementation |
| Audience | Platform/billing-admin engineering, Core Org & Membership and Group Mapping Service teams (as `CAT-I1`/`CAT-I2` consumers), the Audit Log Service team (as the `CAT-I2` consumer of `audit_query_window_days` and the AL-5 callee, §7.6.1), SRE |
| Owner database | RDS PostgreSQL `catalog_admin` |

### Revision history

| Version | Date | Notes |
|---|---|---|
| 1.66 | 2026-12-23 | **Cross-service compatibility fixes (ADR-0009 follow-up).** (1) `RoleCatalogChanged` event: removed `omitempty` from `tenant_id` in `roleCatalogChangedData` so platform-default role changes publish `"tenant_id": null` explicitly rather than omitting the field — consumers using `*string` or `*uuid.UUID` decode both correctly, and the JSON schema already declared `tenant_id` as `type ["string","null"]`. (2) Migration `000005_roles.up.sql`: platform-default role seed now uses fixed deterministic UUIDs (`00000001-0001-0001-0001-00000000000N`, N=1–6) instead of `gen_random_uuid()`, stable across every environment. (3) Messaging topology: `catalog-groupmap-roles-q` and `catalog-realm-q` queues added to `scripts/init-floci.sh` and `deploy/messaging/sns_infrastructure.tf.example`; `catalog-orgm-q` subscription filter extended to cover all three event types (`DepartmentCatalogChanged`, `PlanCatalogChanged`, `RoleCatalogChanged`). (4) iam-audit-log taxonomy updated to accept `config.role.created`, `config.role.updated`, `config.role.retired` (without this, every CAT-R1/CAT-R3 audit delivery would receive `422 UNKNOWN_ENTRY_TYPE`). No contract change; no code change to this service's API or domain layer. |
| 1.65 | 2026-12-21 | **Company Defined Roles — ADR-0009 Option C.** (1) **New table:** `roles` (`000005_roles.up.sql`) — `id uuid PK`, `name text NOT NULL`, `display_name text NOT NULL`, `tenant_id uuid` (NULL = platform default), `requires_mfa bool`, `is_active bool`, `is_assignable bool`, timestamps; `UNIQUE(name) WHERE tenant_id IS NULL` partial index; `prevent_role_name_change` trigger (name immutable). Six platform defaults seeded: `tenant_owner`, `tenant_admin`, `tender_admin`, `director`, `managing_director`, `member` (non-assignable). (2) **API — tenant-facing:** CAT-R1 `POST /api/v1/tenants/:id/roles` (create custom role), CAT-R2 `GET` (list platform defaults + tenant customs), CAT-R3 `PATCH /:role_id` (update `display_name`/`requires_mfa`/`is_active`; platform defaults: only `display_name` changeable, `422 platform_role_field_locked` for the others), CAT-R4 `DELETE` always `405`. Requires `tenant_admin` or `tenant_owner` with JWT `x-tenant-id` matching path `:id`; service identities rejected. (3) **API — internal mesh:** CAT-I3 `GET /api/v1/internal/roles[/:role_id]` — bulk or single; `?tenant_id=<uuid>` returns platform defaults + tenant customs; `iam-system` only. (4) **Event:** `RoleCatalogChanged` published best-effort to `iam-catalog-events` SNS after every CAT-R1/CAT-R3 write; payload: `role_id`, `tenant_id` (null for platform defaults), `name`, `requires_mfa`, `is_active`, `change_type` (created/updated/retired). Routed to `catalog-orgm-q` (org-membership clears `om:roles`), `catalog-groupmap-roles-q` (group-mapping clears `gm:roles`), `catalog-realm-q` (realm-provisioner updates Keycloak `requires-mfa` realm role). (5) **Audit:** `config.role.created`, `config.role.updated`, `config.role.retired` entries enqueued in the same transaction as every CAT-R1/CAT-R3 write; `tenant_id = audit.PlatformTenantID`; idempotency key uses `updated_at` (no `record_version` on roles — the `FOR UPDATE` lock serialises concurrent updates). (6) **Caching:** no service-layer cache for roles (ADR-0009 decision: direct Postgres reads); downstream consumer caches (`om:roles:{tenant}`, `gm:roles:{tenant}`) invalidated event-driven. |
| 1.64 | 2026-12-04 | **Operator console contract (frontend hand-off `iam-operator-handoff.md`, OP-FE-Q10/Q11/Q12).** (1) **New CAT-6a `GET /api/v1/operator/departments`:** CAT-6 sits outside `/api/v1/operator/*`, the only prefix AuthZ Enrichment admits an operator token on, so the console (O1) could not list departments; CAT-6a returns the same `{items}` body (retired departments included by default, `active_only=true` optional, each item with `record_version`), `platform_operator` only, same `cat:departments` read-through, no write, no audit entry, no new env var. (2) **`409 optimistic_lock_conflict` now carries the row's current `record_version` as a top-level problem member** (RFC 9457 extension), for CAT-2, CAT-5 and CAT-5a (CAT-5a: the trial-profile row's own version). Before, the value was only inside the `detail` text (`... (current record_version: N)`), which is kept unchanged; §17's text had described a flat `record_version` field that the RFC 9457 migration had silently dropped. Additive, no status change. (3) Documents, without changing behaviour: CAT-3 stays `405`; retirement is `is_active=false` and is non-cascading (§6.4, §8.1); operator writes are audited with `actor.type=user`, `tenant_id=audit.PlatformTenantID`, so no tenant Owner sees them (§7.6.1). Tests: `TestOperatorListDepartments_*`, `TestPatchPlan_StaleVersion_409CarriesCurrentRecordVersion`, the extended CAT-2/CAT-5a 409 tests (e2e). |
| 1.63 | 2026-11-29 | **Entitlements' `catalog-refresh` reconciler admitted at L4 (CD-19; Entitlements PR #14, option A).** Entitlements now runs an hourly CronJob that reads CAT-I2, and CAT-I2a for each changed plan, then recomputes tenants. It is the backstop for a lost `PlanCatalogChanged`. Its Job pods carry `app.kubernetes.io/name: commercial-entitlements-reconciler`, not the server's label, so they don't become endpoints of the Entitlements Service. The NetworkPolicy's `commercial` rule now has one peer per `commercialCallers.podSelectors` entry (default: the server and the reconciler; namespace `commercial` AND the pod label). Both run as the `commercial-entitlements` ServiceAccount, so the Istio rule (by principal, CAT-I2/CAT-I2a only) is unchanged. `cd19-access-matrix.py` now requires both label sets and still rejects any other `commercial` pod labels. §20 Entitlements row updated. No code change. |
| 1.62 | 2026-11-29 | **Single-plan reads now carry `trial_profiles` (Entitlements hand-off CAT-1, ENT-D6 / CD-51); §4.4 brought in line with the PR #36 migration consolidation.** `PlanRepository.FindByCode` loads the plan's `plan_trial_profiles` rows in the same transaction as the plan row, through the same `trialProfilesFromTx` the bulk read uses, so CAT-I2a and CAT-4 `GET /plans/:code` return the same `PlanResponse` as one CAT-I2 item, as v1.61's CAT-I2a row already specified. Before this, both returned a plan without `trial_profiles`, and Entitlements' `RefreshPlan` (CAT-I2a) put every trial tenant on the paid plan's limits. No contract change: the field was already in `PlanResponse` (`omitempty`). Docs: §3 tree, §4.2 `plan_trial_profiles` (seeded with the ENT-D6 values in `000001_init_schema`, not NULL), §4.4 (one migration; a database stamped at the deleted version 2 or 3 fails startup with `ErrVersionNotInSource`), §5.3 CAT-I2a/CAT-4 rows (CAT-4's cache cell corrected: the `/:code` form is not cache-fronted), §5.4 CAT-I2, §8.4.4 diagram, §10.3, §14.5. Tests: `TestPlanRepository_FindByCode_IncludesTrialProfiles`, `TestPlanRepository_FindByCode_TrialProfileQueryError`, `TestMigrateSchema_PreConsolidationVersionFailsStartup` (postgres); `TestInternalPlanByCode_TrialProfilesSeededENTD6`, `TestInternalPlanByCode_ReflectsTrialProfilePatch`, `TestGetPlan_TrialProfilesIncludedInResponse` (e2e). |
| 1.61 | 2026-11-26 | **CAT-I2a: single-plan internal endpoint (`GET /api/v1/internal/plans/:code`) added, closing the entitlement-service compatibility gap (catalog-gap-fix.md GAP-1, CD-19 extended).** No new service-layer method (`PlanService.GetByCode` already existed for CAT-4); the change is purely at the inbound HTTP and mesh-auth layers: (1) `InternalHandler.PlanByCode` handler with defense-in-depth `requireInternalCaller` check. (2) Route registered in the `internal` group. (3) `RequireInternalRole`'s `commercial-system` allowlist extended from `{"/api/v1/internal/plans"}` to `{"/api/v1/internal/plans", "/api/v1/internal/plans/:code"}`. (4) Istio AuthorizationPolicy paths for `commercial-entitlements` and `planReaders` extended to `["/api/v1/internal/plans", "/api/v1/internal/plans/*"]`. (5) CD-19 access-matrix CI script updated to match. GAP-2 (event field name) verified as already correct — no code change. §5.1–§5.4 and CD-19 (§16) updated. |
| 1.60 | 2026-11-18 | **`platform-audit` release N+1 (the contract); legacy audit metrics retired.** No environment ran this service in production, so N+1 follows release N without a wait. `AdoptAuditOutbox` runs `auditoutbox.FinishAdoption` between `AdoptAsBuilt` (kept: a fresh database gets the as-built table from `000002`) and `ApplySchema`, dropping the `platform_audit_compat` trigger (§4); rollback to pre-library code needs `auditoutbox.ReinstallCompat` first. `iam_catalog_admin_audit_delivery_total`, `iam_catalog_admin_pending_audit_entries`, `iam_catalog_admin_audit_delivery_enabled`, the Runner `Observer` that fed them and the `IAMCatalogAdminAuditEntriesRejected` / `IAMCatalogAdminAuditDeliveryStalled` alerts are removed; audit delivery is observed and alarmed only through `platform_audit_*` and platform-audit's `PlatformAudit*` rules (§7.6.1, §11.2, §11.5, §20, §20.6). |
| 1.59 | 2026-11-18 | **Body sections brought in line with the `platform-audit` adoption (v1.58).** §3 package layout and §3.1/§3.2/§3.3.3 dependencies (`platform-audit` v0.1.1, `platform-gincommon` v2.6.0, `platform-events` v2.3.0; `otelhttp` now indirect; the `auditlog` adapter gone), §4.2–§4.4 (`pending_audit_entries` carries `tenant_id` = `audit.PlatformTenantID` written at enqueue; `MigrateSchema` runs `AdoptAuditOutbox`), §7.2, §8.4.1, §10.1, §10.6, §11.2, §11.3, §12 (env table: `AUDIT_LOG_BASE_URL` required outside dev, `AUDIT_PLATFORM_TENANT_ID` removed, `AUDIT_SOURCE_SERVICE` added, malformed `AUDIT_*` fails startup; grace period 55 s), §13.1, §14, §15.4, §18, §18.4 (entry types include deploy-ahead `config.plan.trial_profile.updated`), §19.4, §20.6 (now points to `docs/observability/runbooks.md` and `catalog-admin-config audit-admin`). §7.6.1's v1.40 mechanics and the decision register are left as records. No code or contract change. |
| 1.58 | 2026-11-18 | **Audit delivery moved to the shared `platform-audit` v0.1.0 library (outbox mode, as-built adopter; platform-audit `docs/guides/iam-adopters.md` §5.2, LLD §19.3).** CAT-D14's guarantees are unchanged — an entry is enqueued in the write's own transaction and delivered at least once to AL-5 under the same keys — but the mechanism is now the library's:<br>- **Removed:** the hand-rolled drainer (`audit_delivery.go`'s `startAuditDelivery`/`runAuditDelivery`/`runAuditBacklog`), `AuditDeliveryService` (`DrainOnce`/`ClaimDue`/`Mark*`), the AL-5 client (`internal/adapter/outbound/auditlog`), `PendingAuditEntryRepository`, and `AUDIT_PLATFORM_TENANT_ID` (the library writes `audit.PlatformTenantID` at enqueue).<br>- **Schema:** `000002_pending_audit_entries` is unchanged. `MigrateSchema` now runs `auditoutbox.AdoptAsBuilt(AsBuiltCatalogAdmin)` then `auditoutbox.ApplySchema` after the domain migrations (release N, the expand: a compatibility trigger keeps the pre-library code's writes valid during rollout/rollback; release N+1 runs `FinishAdoption`; `ReinstallCompat` before rolling N+1 back).<br>- **Enqueue:** the repositories call `auditoutbox.Enqueuer.Enqueue` on their own transaction with the pre-library key (`domain.AuditKey`) and `IDFromKey`, so old and new pods agree on every key.<br>- **Delivery:** `auditoutbox.Runner` on the app pool (the table has no row security), configured from the `AUDIT_*` environment by the library's `config.FromLookup`; `CheckEnqueueAccess` and the runner's access check fail startup; `Runner.Alive()` is in `/healthz`, never `/readyz`; the runner keeps delivering through the API drain and stops after it (`AUDIT_LOG_TIMEOUT` + 5 s, 10–15 s; `terminationGracePeriodSeconds` 50 → 55).<br>- **Classification** is the library's (§6.4 rev 1.2): 401/403 now wait as `not_admitted` instead of parking; `422 UNKNOWN_ENTRY_TYPE` waits as `skew` (CAT-5a's `config.plan.trial_profile.updated` until Audit Log ships the type).<br>- **Observability:** the library's `platform_audit_*` metrics, rules and dashboard; the legacy `iam_catalog_admin_audit_*` metrics and the two `IAMCatalogAdminAudit*` alerts are fed by the Runner's `Observer` for the compatibility period and removed in N+1.<br>- **Operations:** parked rows are handled with `catalog-admin-config audit-admin` (list, list-waiting, requeue, discard, resolve over the library's audited helpers).<br>- **Config:** `AUDIT_LOG_BASE_URL` is required outside dev.<br>§7.6.1's mechanics below describe v1.40's drainer and are superseded where this row differs. |
| 1.57 | 2026-11-12 | **CD-51: `plan_trial_profiles` table and CAT-5a endpoint documented; `TrialProfileFullPlan` domain constant added (Commercial HLD §5.2).** The `plan_trial_profiles` table (migration `000003_plan_trial_profiles`, shipped Nov 2026) is now described in §4.2: 6 rows (3 plans × 2 stored profiles — `trial_specific` / `reduced_plan`), seeded with all-NULL limits (NULL = inherit the parent plan's value, not unlimited), editable via CAT-5a. §4.4 migration table updated from two entries to three. §5.3 endpoint catalogue adds CAT-5a (`PATCH /api/v1/operator/plans/:code/trial-profiles/:profile`). §5.4 adds the full CAT-5a spec, including the four-profile taxonomy (Commercial HLD §5.2): `trial_specific` and `reduced_plan` are stored here; `full_plan` has no rows (Entitlements reads the `plans` table directly); `custom` is entirely owned by Entitlements' `trial_entitlement_overrides` table. Code: `domain.TrialProfileFullPlan = "full_plan"` constant added to `plan.go`; `PlanService.PatchTrialProfile` returns `404 plan_not_found` for `full_plan` (no row exists to update). No DB change — `chk_trial_profile_name` still enforces `IN ('trial_specific', 'reduced_plan')`; `full_plan` is a domain-layer constant only. |
| 1.56 | 2026-10-22 | **CAT-I2 for callers outside IAM — `planReaders` (Workflow open question I3).** The Workflow Definition Service reads the plan table (`workflow_template_limit`) as `iam-system`, but the v1.53 NetworkPolicy admits only the named IAM `internalCallers` (same namespace), so its calls were dropped. New Helm list `planReaders` (namespace, pod labels, ServiceAccount): each entry renders a NetworkPolicy ingress rule on the API port and, when the CD-19 AuthorizationPolicy is rendered, an Istio rule for `<trustDomain>/ns/<namespace>/sa/<serviceAccount>` limited to `GET /api/v1/internal/plans` — the same scoping as Entitlements, so a non-IAM caller presenting `iam-system` reaches only CAT-I2 at the mesh layer. Default entry: `workflow-definition-service` (pod label and ServiceAccount from its chart) in namespace `workflow-app` (platform namespace list in the AWS dev-environment HLD; Definition Service LLD §11.1). No code or API change; the response shape (`plans[]` with nullable `workflow_template_limit` ≥ 0, `record_versions`) and `PlanCatalogChanged` are unchanged. |
| 1.55 | 2026-10-22 | **Revived the closed v1.53/v1.54 branch (PR #16, unmerged) onto v1.52's `main`.** Its rows were 1.45/1.46, numbers `main` had since used for different revisions, so they are renumbered 1.53/1.54 (only lines that branch introduced; its `v1.46` references now read `v1.54`). Reconciliation: (1) `platform-gincommon/v2` v2.1.0 and RFC 9457 are kept from v1.52 — v1.54's `NormalizeAuthErrors`/`bufferedWriter` and `HandleError` are superseded (gincommon renders `application/problem+json` itself); v1.54's request-deadline handling survives as `abortWithError`, which every handler now calls (deadline → gincommon's `503 REQUEST_TIMEOUT`, client disconnect → 499), and its new 400 detail is a `validationErrors[].field` entry on `VALIDATION_ERROR`. (2) `pkg/pgstate` (v1.45) is kept and now built on pgcommon v2's structured SQLSTATE helpers; `pgstate.IsUnavailable` adds 55P03 `lock_not_available` to the 503 classes in both `wrapConnErr` and `domainToProblem`. (3) The operator-route service-identity gate (v1.54) also refuses `commercial-system` (CD-19, v1.49), not only `iam-system`. (4) Metrics: v1.45's service-side `platform_dependency_request_seconds{dependency, result}` clashed with the registry/platform-events shape `{dependency, operation, outcome}` (platform-events' SNS/codec series were disabled by the duplicate registration); AL-5 calls are now recorded on the shared collector (`dependency="auditlog"`, `operation="write_entry"`, `outcome=success|failure|error`). v1.45's `iam_catalog_admin_event_publish_total` duplicated platform-events' `platform_messages_published_total{topic, event_type, outcome}` and is removed; `IAMCatalogAdminEventPublishErrors` and the dashboard panel use the library metric. (5) The 3 s detached, logged publish (v1.54) also covers `PlanCatalogChanged`, and CAT-5's `cat:plans` invalidation uses the delayed double delete. (6) `networkPolicy.internalCallers` adds `iam-delegation` (CAT-7 caller since DLG-CAT-GAP-001); `values-prod.yaml`'s `APP_ENV: production` (which gincommon v2 rejects at startup) is now `prod`; `terminationGracePeriodSeconds` 45 → 50 (5 s `SHUTDOWN_DELAY` + 30 s API + 10 s metrics drain no longer fit 45). (7) Runtime image stays on v1.52's `static-debian12` digest with the bookworm CA-bundle stage; `.trivyignore` keeps `DLA-4845-1` and v1.54's expiring `DLA-4792-1`. |
| 1.54 | 2026-10-03 | **Shared libraries at latest, incorporated like `iam-org-membership`.** `platform-gincommon` v1.4.0 → v1.6.0 (`platform-pgcommon/v2`, `platform-events/v2` already latest at v2.0.0). Tracing via `gincommon.InitTracingWithConfig` with the metrics identity; `db.query` spans via `gincommon.NewSpanTracer` (hand-rolled `otel_tracer.go` removed); `/metrics` via `gincommon.MetricsHandler()`; SQLSTATE 57/58 via `pgcommon.IsOperatorIntervention`/`IsQueryCanceled`/`IsSystemError`. **Fixed:** a request timeout was answered `500 internal_error` and recorded as 200 — `TimeoutMiddleware` is now `GinConfig.RequestTimeout` (innermost in observability), `HandleError` leaves an expired request deadline to gincommon's 503 (client disconnect → 499), and `NormalizeAuthErrors`' writer no longer flushes an empty 200 or keeps `c.Writer` on its buffer. **Observability:** `docs/observability/` added (identity, tiers, generated metric inventory, renamed metrics, alert runbooks), with `make metrics-lint` (platform-gincommon `metricslint` on the production scrape) in CI; it moved `iam_catalog_admin_audit_delivery_total{outcome}` to the registry's values `success`/`failure`/`error` (were `delivered`/`rejected`/`retry`, same meaning; §11.2). `iam_catalog_admin_*` collectors are now built with gincommon's Tier 3 constructors (identity injected, rules enforced at startup; nil-safe recording helpers until `Register`), and every alert carries a `runbook` annotation pointing at its entry in `docs/observability/runbooks.md` (CI-checked). **Env/Helm alignment:** `PG_STATEMENT_TIMEOUT`/`PG_LOCK_TIMEOUT` are applied by pgcommon v2 per transaction, so this service's `DSNFromEnv`/`ApplyStatementTimeout` were removed (they double-applied the timeout and capped migrations at 5 s); a lock timeout (55P03) answers `503 db_unavailable` like a statement timeout. Helm drops the dead `OTEL_SERVICE_NAME` (it named traces `catalog-admin-config` while metrics said `iam-catalog-admin`) and the ignored `PG_SSLMODE`, points `OTEL_EXPORTER_OTLP_ENDPOINT` at the collector (was empty, i.e. `localhost:4317`), and adds what `iam-org-membership` passes and the libraries read: `PG_LOCK_TIMEOUT`, the OTel tuning set, `LOG_LEVEL`/`LOG_SAMPLING`, `DOCS_ENABLED`, and `DOCS_AUTH_TOKEN` as an optional secret (§12). **Production-readiness review fixes:** (1) the NetworkPolicy admits the API port only from the gateway and named callers (`networkPolicy.internalCallers`: org-membership, group-mapping, audit-log) instead of any pod in the namespace, and operator routes reject the `iam-system` service identity (403 `insufficient_role`), so a forged header can no longer make an unattributable catalog write; (2) the `DepartmentCatalogChanged` publish runs on a context detached from the request's cancellation and bounded at 3 s, and a failure is logged (also by the publisher, which now gets the logger); (3) department `code` must match `^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`, `name`/`display_name` are trimmed and limited to 200 characters without control characters, and a Postgres data exception (class 22) is a 400; (4) `cat:*` invalidation deletes twice, the second time 2 s later, so a read racing the write cannot keep a stale catalog for the whole TTL, and a failed delete is logged; (5) the server keeps serving for `SHUTDOWN_DELAY` (5 s) after SIGTERM before draining, Helm sets `GOMEMLIMIT` (230MiB) and the AL-5 client drains response bodies for connection reuse. No wire-contract change beyond timeouts now returning gincommon's 503. |
| 1.53 | 2026-10-01 | **Platform Observability Standard metrics contract adopted (platform-gincommon / -pgcommon / -events, unreleased).** The libraries emit only `platform_*` names. `main.go` sets `gincommon.Config.Domain = "iam"` (else `OBSERVABILITY_DOMAIN`) and `Environment = APP_ENV`, initialises pgcommon and platform-events metrics through `pgmetrics.InitWithIdentity` / `events.InitMetrics` (identity from `gincommon.MetricsConstLabels()`, before `pgcommon.NewPool`), and §11.2/§11.5 queries move to `platform_http_*` with `domain, service, environment` aggregation. The `catalog_admin_*` twins are removed (never deployed). The prod/staging startup checks and the docs gate now key on `APP_ENV=prod` (they keyed on `production`, which the chart never set). |
| 1.52 | 2026-10-18 | **RFC 9457 Problem Details adoption complete (CD-31 resolved).** All HTTP error responses now carry `Content-Type: application/problem+json` and the standard `{type, title, status, detail, errorCode, traceId, timestamp}` envelope. Implementation: `domainToProblem` (`internal/adapter/inbound/http/errors.go`) maps every `*domain.DomainError` sentinel and infrastructure error to a typed `*problem.Error` registered via `problem.MustType`; all handlers call `gincommon.AbortWithProblem`. `gincommon.ObservabilityMiddlewares` is the sole global error boundary; panic recovery, 401 normalization, and all error rendering are delegated to `platform-gincommon/v2`. The last legacy error path — `GET /asyncapi`'s YAML parse failure — was migrated from `{"code":"internal_error","message":"..."}` to `problem.NewInternalError(err)`. `NormalizeAuthErrors` removed; `HandleError`/`domainErrorStatus`/`newErrorResponse`/`ErrorResponse` all removed. `platform-gincommon` upgraded v1.6.0 → `/v2` v2.0.0 (module path change, adds `pkg/problem` and v2 API). `platform-pgcommon/v2` v2.0.1 → v2.0.2. `govulncheck` reports 0 findings. CD-31 is now RESOLVED. §17 error taxonomy updated to reflect RFC 9457 field names (`errorCode` UPPER_SNAKE_CASE replaces `code` lowercase). All documentation files (`README.md`, `ARCHITECTURE.md`, `CHANGELOG.md`, `.claude/CLAUDE.md`, `.claude/development-guide.md`) updated in the same pass. |
| 1.51 | 2026-10-15 | **Dependency and security maintenance.** Go toolchain 1.26.6 → 1.26.9 (fixes 12 stdlib vulns — GO-2026-6613 et al, in `net/http`, `crypto/tls`, `html/template`, `net/textproto`; `go.mod` directive updated). `platform-pgcommon` major module upgrade v1.3.0 → `/v2` v2.0.1 (CAT-GAP-011: fleet alignment with `iam-audit-log`'s v2.0.1); all 17 Go source files import paths updated from `platform-pgcommon/…` to `platform-pgcommon/v2/…`; `pgmetrics.InitWithRegisterer(name, version, reg)` in `main.go` replaced by `pgmetrics.InitWithIdentity(pgmetrics.IdentityFromLabels(constLabels), reg)` (v2 API adopts Observability Standard `{domain,service,environment}` identity). `golang.org/x/net` v0.59.0 → v0.61.0 (GO-2026-6617: HTTP/2 HPACK race). Direct dep updates: `prometheus/client_golang` v1.25.0, `redis/go-redis/v9` v9.23.0, `alicebob/miniredis/v2` v2.40.0, `aws-sdk-go-v2` core v1.47.3 + sub-module patches, `x/crypto`/`x/sys`/`x/text`/`x/sync` latest. `govulncheck` reports 0 findings. CAT-I1 response wire contract test added (`TestInternalHandler_Departments_CAT_I1_WireContract`) pinning all JSON field names and types for downstream consumers — closes GM-GAP-004. CAT-I1 SLO (`≤30 ms p99`) published in README with consumer alerting guidance — closes GM-GAP-005. `iam-group-mapping` now an active CAT-I1 caller (`catalog-groupmap-q` live); "(consumer pending)" and "(future)" qualifiers removed from all docs. Swagger regenerated — now includes `api_rate_limit_rps`, `api_request_budget_monthly`, `llm_token_quota_monthly`, `model_tier` in `PlanPatchRequest`/`PlanResponse` definitions. |
| 1.50 | 2026-10-15 | **Commercial HLD gap closure — CD-41, CD-28, CD-37, CD-45, CD-2, CD-31, CD-18 (TL decisions 2026-10-15).** **CD-41 (model_tier — BUILD):** TL decision: model access is a catalog grant `model_tier`; Catalog → Entitlements → Model Gateway. Added `plans.model_tier text NOT NULL CHECK (model_tier IN ('basic','standard','premium'))` to `000001_init_schema` (in place — pre-production path). Seed (pending Product confirmation): starter→basic, pro→standard, enterprise→premium. `domain.Plan.ModelTier string`; `domain.PlanPatch.ModelTier *string`; `planCols`/`scanPlan`/`Update()`; `PlanResponse.ModelTier`/`PlanPatchRequest.ModelTier`; `planToResponse()`; handler `parseRequiredString` (null rejected → 400); CAT-5 service validation (only basic/standard/premium; null rejected); `PlanUpdatedAudit` diffs `model_tier`; unit + e2e tests (seeds, valid/invalid/null, event-on-success). §4.2 DDL updated; §16 CAT-D16 added; §18.3 Entitlements row updated. **CD-28 (dedicated_workflow_queue — BUILD data+docs):** TL decision: Enterprise-only, delivered as `feature_set` grant, reaching Workflow through x-feature-flags. Enterprise seed updated to `{"require_mfa_all_users_allowed": true, "dedicated_workflow_queue": true}`. CAT-5 can add/remove the key like any other `feature_set` entry. Downstream recompute note: Core (iam-org-membership) merges `plans.feature_set` into `tenants.feature_flags` at plan-change time only (I-8); existing Enterprise tenants will NOT receive `dedicated_workflow_queue` until their plan is recomputed. Core needs either (a) a recompute on `PlanCatalogChanged` or (b) a one-off backfill migration. See §16 CD-28 note. Unit + e2e tests. **CD-37 (residency — CHECK):** TL decision: residency available on all plans, stored in Core — no catalog grant. Confirmed: no `residency`/`strict_residency` key in seeds, migrations, or tests. LLD note: "residency is not plan-gated (CD-37 decision)." **CD-45 (rollout flags — CHECK):** TL decision: `feature_set` contains paid features only; LLM rollout flags live in the LLM team's own mechanism. Confirmed: no dotted keys (`llm.refiner.*` style) in seeds/migrations/tests. Added CAT-5 validation rejecting `feature_set` keys containing `"."` (`400 invalid_feature_value`) — clean guard enforcing the policy. Unit + e2e tests. LLD note: "feature_set contains paid plan features only (CD-45)." **CD-2 (NULL semantics — CHECK):** TL decision: keep override split. Confirmed unchanged: `workflow_template_limit`/`tender_limit`/`llm_token_quota_monthly`/`api_request_budget_monthly` NULL = unlimited (CAT-D6); `api_rate_limit_rps` NOT NULL; `model_tier` NOT NULL. **CD-31 (error format — CHECK):** TL decision: RFC 9457 migration in a future phase. Confirmed: existing tests pin `validation_error` (e2e plan_test.go) and `insufficient_role` (e2e endpoints/department_create/department_patch tests). LLD note: "Planned: RFC 9457 migration (CD-31)." **CD-18 (queue spelling — DOCS CHECK):** TL decision: `-notification-q`. grep confirmed no `-notif-q` anywhere in docs or config. Clean. Migration path for all three schema changes: in-place edit of `000001_init_schema` (pre-production; no environment has applied a prior migration history). |
| 1.49 | 2026-10-14 | **CD-19: commercial-system principal admitted to CAT-I2 only (Entitlements integration).** The Entitlements service (`commercial-system`, UUID `00000000-0000-0000-0000-0000000000c1`) is now a named caller of `GET /api/v1/internal/plans` (CAT-I2). It is NOT admitted to any other route — CAT-I1, CAT-4, CAT-5, operator routes, or public routes all return `403` for `commercial-system`. Implementation layers: (1) `domain.CommercialSystemActorID = "00000000-0000-0000-0000-0000000000c1"` constant next to `SystemActorID`. (2) `requestctx.IsCommercialSystem()` checks `HasRole("commercial-system")`. (3) `IdentityBridgeMiddleware`: maps the literal `"commercial-system"` x-user-id to `CommercialSystemActorID` UUID (NOT `uuid.Nil`) so request logs/audit show a distinct identity. (4) New `RequireInternalRole()` group-level middleware (admits `iam-system` OR `commercial-system`); replaces `RequireSystemRole()` on the `/internal` router group. (5) New `requireInternalCaller()` in-handler gate for CAT-I2 (admits both); CAT-I1 keeps `requireSystem()` (iam-system only). (6) Helm: `commercialCallers.enabled/istio.enabled/trustDomain/existingCallerNamespaces`; NetworkPolicy ingress from `commercial` namespace, pod label `app.kubernetes.io/name=commercial-entitlements`; new `templates/authorizationpolicy.yaml` (Istio `security.istio.io/v1`, two rules: existing IAM callers + commercial-entitlements SA → GET /api/v1/internal/plans); dev/staging/prod values files. (7) Tests: `TestCommercialSystemActorID_LiteralUUID`, `TestIdentityBridgeMiddleware_CommercialSystem_MappedToUUID`, seven e2e CD-19 tests covering 200/403 across all routes. Entitlements must call CAT-I2 as `commercial-system` (x-user-id = UUID, x-tenant-roles = commercial-system), NOT as iam-system. Billing is NOT admitted (never reads the catalog). §5.4, §10.3, §10.6, §17 `insufficient_role`, §18.3 all updated in the same pass. `make swag` regenerated. |
| 1.48 | 2026-10-14 | **CD-16 continued: bigint for monthly quotas; `api_rate_limit_rps` made mandatory; stricter validation; RPS ceiling; CD-16(b) naming note.** `llm_token_quota_monthly` and `api_request_budget_monthly` widened from `int` to `bigint` (values > 2 147 483 647 are valid for large Enterprise deals); `api_rate_limit_rps` changed from nullable `int` to `int NOT NULL` (an unlimited RPS would leave the Envoy ingress without burst protection — IAM HLD §7.3 `int NOT NULL`). Validation tightened: monthly quotas now reject 0 as well as negatives (`> 0` or `NULL`); RPS rejects `null`, 0, negatives, and values above `PlanService.rpsCeiling` (default 10 000, `WithRPSCeiling`). New handler parser `parseRequiredInt` rejects an explicit `null` for RPS with `400 validation_error`. Domain types: `Plan.LLMTokenQuotaMonthly *int64`, `Plan.APIRequestBudgetMonthly *int64`, `Plan.APIRateLimitRPS int`; `PlanPatch.LLMTokenQuotaMonthly **int64`, `PlanPatch.APIRequestBudgetMonthly **int64`, `PlanPatch.APIRateLimitRPS *int`. Audit: new `derefInt64` helper; RPS diffs as `int` directly. CD-16(b): column name stays `tender_limit` (shipped; renaming would break consumers); mapping note added to §4.2, Swagger `TenderLimit` comment. Migration: 000001 edited in place (pre-production). Swagger regenerated. Tests: `TestPlanService_Patch_MonthlyQuotas_ZeroAndNegativeRejected`, `TestPlanService_Patch_RPS_Validation`, `TestPlanQuotas_BigintRoundTrip`, `TestPlanQuotas_RPSConstraints`, `TestPlanSeeds_MatchHLD`. §4.2 DDL, prose, CAT-D6 update, README, ARCHITECTURE updated in the same pass. |
| 1.47 | 2026-10-14 | **CD-16 (Commercial HLD): three metered-quota columns added to `plans`; seed data corrected; migrations consolidated to two.** All three columns (`llm_token_quota_monthly`, `api_request_budget_monthly`, `api_rate_limit_rps`) initially as nullable `int` (NULL = unlimited; widened to correct types in v1.48 immediately following). Seed values per Commercial HLD §6.2: Starter 500K/250K/10 rps; Pro 5M/2.5M/50 rps; Enterprise 25M/25M/200 rps. Seed corrections (CD-16c): `starter.tender_limit` 10→25, `starter.trial_duration_days` 30→14, `pro.tender_limit` 100→250, `pro.sso_enabled` false→true. Migration consolidation: `000003_plans_audit_query_window_days` folded back into `000001_init_schema` (pre-production, no environment had applied it); only two migrations now exist (`000001`/`000002`). Code: `domain.Plan`/`PlanPatch` gains three new `*int`/`**int` fields; `planCols` and `scanPlan` updated; `Update()` handles the new patch fields; `PlanResponse`/`PlanPatchRequest` extended; CAT-5 validation adds non-negative checks; `PlanUpdatedAudit` diffs all three new fields. Swagger regenerated. Tests: `fakePlanRepo.Update` extended; e2e field-presence assertions updated; two new postgres integration tests (`TestPlanQuotas_SeededToHLDValuesWithoutBumpingVersions`, `TestPlanQuotas_SeedCorrections_StarterTrialAndProSSO`). Docs: §4.2 DDL, §4.4 migration table, §5.4 CAT-I2 callers, §8 write-flow descriptions, §17 validation taxonomy, README, ARCHITECTURE all updated in the same pass. |
| 1.46 | 2026-10-07 | **TND-Q3: five additional system departments added to the global catalog.** `000001_init_schema` seed extended with `TENDER_BD` (Tender / BD), `CONTRACTS` (Contracts), `PLANNING` (Planning), `HSE` (HSE), and `QA_QC` (QA / QC), all `is_system = true`. Global system-department count updated from 5 to 10 throughout: §2.1 scope description, §2.3 glossary "System department" definition, §13.4 Environments ("ten system departments"). No wire-contract change — `departments` is an open-ended list; the seed addition is transparent to all CAT-I1 consumers (`iam-org-membership`, `iam-group-mapping`). Per-tenant activation/deactivation of the new entries remains `iam-org-membership`'s domain (TND-Q3 §2.2). All sibling docs updated in the same pass: `README.md`, `ARCHITECTURE.md`, `.claude/CLAUDE.md`, `.claude/database.md`, `api/asyncapi.yaml` (code examples), `CHANGELOG.md`, tests. |
| 1.45 | 2026-10-07 | **Compatibility audit, platform-library upgrades, observability standard, new events.** Recorded a compatibility check against `iam-org-membership`, `iam-group-mapping`, and `iam-audit-log`. New: `PlanCatalogChanged` SNS event (CAT-5 writes now publish it so `om:plans` consumers can invalidate immediately); `DepartmentReactivated` change type (`change_type:"reactivated"` for CAT-2 `is_active=true`); `pkg/pgstate` shared SQLSTATE helper (class 57/58) replacing duplicated private functions in `postgres/db.go` and `http/middleware.go`. Upgraded: `platform-events/v2` v2.1.0 (was v1.4.0 — import paths, `InitMetrics` replacing `InitWithRegisterer`, two-publisher `SNSEventNotifier`); `platform-gincommon` v1.6.0 (was v1.3.0 — `Config.Domain`/`Config.Environment`, `MetricsHandler`, `NewSpanTracer` replacing deleted `otel_tracer.go`, `InjectTraceContext` replacing `otelhttp.NewTransport`). New metrics: Tier-1 `platform_dependency_request_seconds{dependency="auditlog",result}` for AL-5; Tier-3 `iam_catalog_admin_event_publish_total{event_type,outcome}` for SNS. New alert `IAMCatalogAdminEventPublishErrors`. DB CHECK violation translation moved from service layer to repository. Metrics server shutdown 30 s → 10 s (within 45 s grace period). All documentation files updated (`README.md`, `ARCHITECTURE.md`, `CHANGELOG.md`, `swagger_info.go`, `.claude/*`, `api/asyncapi.yaml`). No wire-contract change to any public or internal HTTP API surface. |
| 1.44 | 2026-09-25 | **Audit delivery enabled by default: Audit Log confirmed its mesh address (Audit LLD rev 0.17, AL-Q17 resolved).** Helm `AUDIT_LOG_BASE_URL` now defaults to `http://iam-audit-log.iam.svc.cluster.local:8080` (§12), and the Audit Log egress peer is narrowed from any namespace to this release's own namespace (§10.6), because Audit Log is deployed alongside this service. That's a `podSelector`-only peer, so no namespace name is hardcoded; set the URL to `""` to turn delivery off. Audit Log adopted the CAT-I2 plans poller as **AL-D15** (was AL-Q18): 600 s poll, query-time resolution from `plan_code`, stale-if-error (§18.3). No further change is needed here, since Audit Log shares this service's namespace and is admitted by the existing ingress rule. CAT-Q7 has nothing left open. No code change; configuration and docs only. |
| 1.43 | 2026-09-25 | **Audit Log published the `platform_tenant` sentinel (`00000000-0000-0000-0000-0000000000b1`, Audit LLD rev 0.15, AL-D14).** The Helm chart and `.env-example` now set `AUDIT_PLATFORM_TENANT_ID` to it (§12), and test fixtures use it. **Still blocking delivery:** `AUDIT_LOG_BASE_URL`, because Audit Log's LLD doesn't state its own mesh address yet (their AL-Q17, rev 0.16). §18.3 now records that Audit Log's CAT-I2 read path is not yet built (their AL-Q18) and the direction that fits this service's contract. CAT-Q7's remaining items are updated. No code change beyond configuration defaults and test fixtures. |
| 1.42 | 2026-09-25 | **Production-readiness fixes to the v1.40 audit delivery (§7.6.1), from a review of the shipped code.**<br>- **Restore-safe idempotency key.** The key now includes the row's `updated_at`. With `record_version` alone, a database restore to an older backup would make the next edit reuse a key Audit Log already held, and AL-5 would answer it as a replay and silently drop the change. Plans, with their fixed IDs, were most exposed.<br>- **Claim lease covers the batch.** The claim previously set only the retry backoff (2 s on the first attempt), while a batch is delivered one row at a time with a 5 s timeout each. Rows late in a batch were re-claimed and re-sent by other replicas. The claim now leases for batch × timeout + 30 s, and `MarkRetry` sets the backoff.<br>- **No back-to-back hammering.** Only a fully delivered batch re-drains at once; a batch with any failure waits for the tick.<br>- **Backlog visible when delivery is off.** The `pending_audit_entries` gauge is reported even with `AUDIT_LOG_BASE_URL` unset, and there is a new `iam_catalog_admin_audit_delivery_enabled` gauge, so a forgotten URL in production raises `IAMCatalogAdminAuditDeliveryStalled`.<br>- **Metadata capped at AL-5's 8 KiB limit.** Previously an oversized entry, from a large `feature_set` change, would be permanently rejected (`422`). It now records the changed field names instead of their values.<br>- **§15.1 corrected.** It said no PII passes through; audit entries carry the operator's user ID, IP and user agent until delivered.<br>**Document-wide alignment:** header, §1.2, §2, §3 (tree, §3.1 `require` block with direct `otelhttp`, §3.2 ten arch-lint components, §3.3), §4.3, §4.4, §4.8, §5.2–§5.5 (CAT-5 `invalid_feature_value` is `400`, not `422`), §7, §8.1, §8.2, §8.4.1/§8.4.2/§8.4.5/§8.4.9, §9.1, §9.4, §10 (new §10.6 outbound AL-5 edge), §11 (`iam_catalog_admin_*` primary metric names, no audit dashboard panels), §12, §13.1, §14, §15.2–§15.4, §16, §17, §18 (new §18.3 Audit Log; dependency table now §18.4), §19.4, §20.4, new §20.6 audit runbooks and §21.3 updated to match the shipped code (no behaviour change). |
| 1.41 | 2026-09-25 | **`plans.audit_query_window_days` added (CAT-D15), closing the last open item of Audit LLD AL-Q13.** Ownership, type and values were already set by the approved HLD (§6.6 per-tier windows, §7.3 `int NOT NULL`) and by Audit LLD §4.2, so this implements them rather than deciding them.<br>- **Schema:** migration `000003` adds the column with Starter 365 / Pro 1095 / Enterprise 2555, backfilled with `trg_touch_plans` disabled so no `record_version` moves.<br>- **Code:** `domain.Plan`/`PlanPatch.AuditQueryWindowDays`; CAT-5 validation (`>= 1`, else `400 validation_error`); the repository read/write; `PlanResponse`/`PlanPatchRequest` (CAT-4, CAT-5, CAT-I2); Swagger regenerated; CAT-5's audit diff now includes the field.<br>- **Docs:** §4.2 DDL and ER diagram, §4.4, CAT-5 and CAT-I2 in §5.4 (Audit Log added as a CAT-I2 consumer), and §17 `validation_error`. |
| 1.40 | 2026-09-24 | **CAT-Q7 resolved: CAT-1/CAT-2/CAT-5 writes are now audited in Audit Log through AL-5 (CAT-D14 accepted and shipped).** Audit Log answered v1.39's blocker by introducing a platform-scope tenant sentinel for global Catalog entries (platform-owned; never returned by tenant AL-1 queries; operator-queryable). Shipped:<br>- **Schema:** migration `000002_pending_audit_entries` (§4.2, §4.4).<br>- **Domain and ports:** the entry builders and before/after diffs (`internal/core/domain/audit.go`) and the delivery ports (`internal/core/port/audit.go`).<br>- **Write path:** the enqueue inside the department/plan repository write transactions, with a `FOR UPDATE` pre-image, and the caller identity carried from `IdentityBridgeMiddleware` via `port.WithAuditRequest`.<br>- **Delivery:** `AuditDeliveryService`, the AL-5 client (`internal/adapter/outbound/auditlog`), and the in-pod drainer (`cmd/catalog-admin-config/audit_delivery.go`).<br>- **Observability:** metrics `iam_catalog_admin_audit_delivery_total`/`iam_catalog_admin_pending_audit_entries`, and alerts `IAMCatalogAdminAuditEntriesRejected`/`IAMCatalogAdminAuditDeliveryStalled`.<br>- **Configuration:** `AUDIT_LOG_BASE_URL`/`AUDIT_PLATFORM_TENANT_ID`/`AUDIT_DELIVERY_*`/`AUDIT_LOG_TIMEOUT` (§12, Helm values), plus Helm NetworkPolicy egress to Audit Log, opened only when the URL is set.<br>**Corrections to v1.39's §7.6.1 text:**<br>- A PATCH that re-sends current values does *not* bump `record_version` (the `touch_row` trigger's `WHEN (OLD.* IS DISTINCT FROM NEW.*)` guard), so it produces no entry, not an entry with empty `changes`.<br>- The enqueue needed no `TxRunner` seam; it lives inside the existing repository transactions.<br>**Found and fixed while testing:** an undecodable buffer row failed the whole claim, and `wrapConnErr` then reported it as `dependency_unavailable`, blocking every delivery behind it. It is now parked `failed` inside the claim, and the rest are delivered.<br>**Also updated:** §4.3, §4.7, §9.2/§9.3, CAT-FAIL-3/4, §11.2/§11.5, the §18 dependency notes. CAT-Q7 moves to Group C. |
| 1.39 | 2026-09-24 | **CAT-Q7 addressed against the Audit Log Service's now-specified AL-5 contract (Audit LLD rev 0.13, AL-D1), answering its AL-Q13.** CAT-Q7's revisit trigger ("an actual ingest contract exists") has fired. New **§7.6.1** gives Catalog's side of the integration: the CAT-1/CAT-2/CAT-5 → `config.department.created`/`config.department.updated`/`config.plan.updated` mapping, confirmed with `source_event_type` `DepartmentCreated`/`DepartmentUpdated`/`PlanUpdated` (AL-5 provenance names, not SNS events); actor/target/metadata (before/after) and `uuidv5(…, record_version)` idempotency-key rules; and durable delivery through a same-transaction `pending_audit_entries` buffer plus a drainer, following `iam-realm-provisioner` (new **CAT-D14**, Proposed; amends CAT-FAIL-3 for those three writes). **One blocker found and sent back to Audit Log:** AL-5 requires `tenant_id` under RLS `WITH CHECK`, and every Catalog write is global. Catalog asks for an operator-only platform-scope tenant sentinel. CAT-Q7 moves from Group D (deferred) to Group B (cross-team, open — waiting on Audit Log). §7.6 carries a pointer, and CAT-D10 stands as the historical decision it was. No code change: implementation waits until the tenant scope is confirmed, so Catalog doesn't build against a contract that cannot accept its entries (the v1.10 lesson). |
| 1.38 | 2026-09-24 | **Removed the LLD's contradictory "publishes no events" text; recorded what this service does *not* produce.** Prompted by an external LLD that read this document as unclear about whether Catalog publishes any SNS event. Since v1.36 the code has published `DepartmentCatalogChanged` through `platform-events.Publisher`, and §7.2–§7.4/CAT-EVT-1 said so, but several older passages still said otherwise. Fixed: §3 stack line, §3 package tree (`test/integration` exists since v1.37), §3.1 dependency prose and `require` block (`platform-events v1.4.0`, `service/glue` were missing), §3.3.3 (renamed "publisher only"; it had claimed no `platform-events` entry in `go.mod`), the §7 intro ("publishes and consumes no events at all"), §7.5, §7.6 and the dependency-edge note. §7.2 now says outright: (1) department creates/renames/retires are **one** event type, `DepartmentCatalogChanged`, differentiated by `change_type`, with no `DepartmentCreated`/`DepartmentUpdated` event types; (2) **CAT-5 publishes no event**, only a `cat:plans` delete, so nothing here can source a `config.plan.updated`. For the same reader, on record: `plans` has **no `audit_query_window_days` column** (§4.2 is the complete column list), and **CAT-Q7 remains open** (no audit integration). Both are cross-service asks for the Catalog team, not settled facts. No code change. |
| 1.37 | 2026-09-24 | **`DepartmentCatalogChanged` is Glue-framed and schema-governed, like every IAM event** (answers Audit Log's framing question: IAM topics are uniformly Glue-framed). Previously this was the one IAM topic carrying plain envelope JSON. Changes: (1) publish codec `ValidatingCodec(GlueCodec)`, with the version resolved once by definition at startup, required `AVAILABLE`, an unregistered definition failing startup (§7.4.1); (2) `api/asyncapi.yaml`'s message payload is now the `data` object (`DepartmentCatalogChangedPayload`, OPEN) rather than the whole envelope, which is kept as documentation-only `DepartmentCatalogChangedEnvelope`, with the schema file `schema-gov extract`-derived and CI-drift-gated; (3) `schema-registry`/`schema-prune`/`freeze-watchdog`/`schema-health-quarterly` workflows plus Makefile `extract-schemas`/`schema-check`/`schema-validate`/`schema-register`/`schema-verify`/`schema-prune`; (4) `GLUE_REGISTRY_NAME` required with `CATALOG_SNS_TOPIC_ARN` outside dev; (5) floci provisions the registry + schema; (6) a new `test/integration` tier in `make test-ci`. **Found and fixed on the way:** the Terraform example subscribed both queues with `raw_message_delivery = false`, which the platform-events consumer cannot parse (it doesn't unwrap the SNS notification), so every message would have failed downstream. It's now `true`, matching floci and iam-delegation. The Helm chart had no `CATALOG_SNS_TOPIC_ARN` at all and no 443 egress, so the notifier could never be enabled in-cluster. It now has env vars, conditional egress and an IRSA note. The Makefile never ran `internal/adapter/outbound/events` or `cmd/` tests in CI; both are now in `TEST_INTERNAL_PKGS`. Merged coverage is 98.2% (gate 98%). |
| 1.36 | 2026-09-16 | Cross-service compatibility gap fixes (Sep-15 audit). **Gap 10** (`DepartmentResponse.ID` `string`→`uuid.UUID`) and **Gap 13** (tracing verified) were already recorded in the Appendix. **Gap 12** (`DepartmentCatalogChanged` event): `SNSEventNotifier` implemented (`internal/adapter/outbound/events/sns_notifier.go` + tests), `main.go` conditionally wires it on `CATALOG_SNS_TOPIC_ARN`, AWS SDK v2 SNS added to `go.mod`; the Appendix Fix 3 "remaining" table updated to ✅; §7.2 rewritten from "None" to document the new conditional SNS publish; CAT-EVT-1/CAT-EVT-4 updated to match. **Gap 11** (`x-tenant-id: uuid.Nil` on CAT-I1/CAT-I2): Appendix Fix 4 added documenting the explicit middleware allowance. No wire-contract change to the API surface (§5) — all changes are internal implementation and event-architecture additions. |
| 1.0 | 2026-08-13 | Initial extraction draft against `org_membership_lld_5.md`'s `departments`/`plans` sections and ADR-0007 (Document 1, `01-hld-delta-decomposition.md`). Approved for implementation. |
| 1.1 | 2026-08-13 | Sign-off review pass against `org_membership_lld_5.md`, cross-checked against Document 1: corrected the `om:departments` cache-key continuity claim (§8), reconciled the two plans-propagation-delay figures and added the `om:memberships` second-hop note (§8), added the department-retirement staleness implication and **CAT-D7** (§8, §14), completed the CAT-2 error-code list (§6), added explicit OP-1–OP-7/PLAN-1–PLAN-6 invariant-transfer statements (§5.1, §5.2), and fixed a typo in §13. This revision additionally brings the document's structure up to the standard set by `iam-lld-realm-provisioner-v1_1.md`: added this revision history, a table of contents, and enriched header fields; expanded §12 (migration invariants / zero-downtime / backward-compatibility subsections) and §13 (now **Observability**, with an SLO table, metrics list, tracing/logging, dashboards, and an alert table); and added new §15–§22 (Configuration, Deployment and Scaling, Testing Strategy, GDPR/Data Lifecycle/Compliance, Open Questions and Sign-off Register, and Appendices A–C). No section numbered ≤14 was renumbered, so Document 1's existing cross-references into this document (e.g. "Document 2 §2") remain valid. |
| 1.2 | 2026-08-13 | Corrected against the actual `iam-catalog-admin` implementation: **CAT-I1**/**CAT-I2** are restated throughout (§6, §7.1, §7.2, §9, §13.1, §16.1, §21) as `GET /api/v1/internal/departments`/`GET /api/v1/internal/plans` — this document previously specified these as `GET /internal/departments`/`GET /internal/plans` (no `/api/v1` prefix), a mesh-internal convention that was never actually implemented and, critically, does not match `iam-org-membership`'s already-built and deployed `CatalogAdminClient`, which calls the prefixed path verbatim. Retroactively changing the code to match this document's original convention would be a breaking, two-repo change against a live integration, not a documentation nit — see new decision register entry **CAT-D8** (§14). No other behavior changed; "mesh-only" continues to mean auth- and NetworkPolicy-enforced (`iam-system` role, `RequireSystemRole`), never path-based. |
| 1.3 | 2026-08-13 | Structural gap-fill against the standard set by `iam-lld-user-profile v1.md`: added a **Document Overview** front-matter section (source-document relationship table); renamed §4 to **"Architecture and Package Layout"** and added **§4.1 Shared library dependencies**, **§4.2 Dependency rules**, and **§4.3 Shared library integration scope** (with `platform-gincommon`/`platform-pgcommon`/`platform-events` sub-subsections); added an **entity-relationship diagram** (§5.5); added an explicit **AWS Glue Schema Registry** non-participation statement (§10.5, for parity with services that do publish events); and added a **Key request flows** subsection with sequence/flow diagrams (§6.1, sourced from the shipped implementation's own `ARCHITECTURE.md`, not fabricated). No section numbered ≤14 was renumbered — all additions are new subsections of existing sections, so every existing cross-reference (including Document 1's "Document 2 §2") remains valid. Confirmed also-present, just under different headings than the reference template: Service Responsibilities and Boundaries (split across §2/§3), API Contract (§6/§7), Caching Design (§8), Concurrency/Consistency/Failure Handling (§11), Security (§9) — no change needed to these. |
| 1.4 | 2026-08-17 | Two doc-only fixes from a code-vs-doc reconciliation pass against the shipped implementation: (1) **§20** was missing `duplicate_code` (409) — a real, exercised CAT-1 error (unique violation on `uq_departments_code`, D-10) already documented in the handler's own Swagger annotation but never copied into this "single consolidated lookup"; added. (2) **§5.2**'s DDL snippet declared `workflow_template_limit int NOT NULL CHECK (... IS NULL OR ... >= 0)` — `NOT NULL` plus a CHECK explicitly allowing `NULL` is self-contradictory, and would make CAT-D6's "`NULL` = unlimited" requirement impossible under a literal read; removed the erroneous `NOT NULL`, matching `tender_limit`'s own line in the same block and the shipped migration (`000001_init_schema.up.sql`), which was already correct. No behavior changed in either case — both are corrections to this document's text, not to the implementation. |
| 1.5 | 2026-08-17 | **§7.2**'s example response was missing each plan item's own `record_version` — present in the shipped payload because `InternalHandler.Plans` reuses CAT-4's `PlanResponse` DTO rather than a second, near-identical one, but the example only showed the top-level `record_versions` map, inconsistent with §7.1's own CAT-I1 example (which already shows a per-item `record_version`). Updated the example to match; added a sentence explaining the field is redundant with the map but harmless/backward-compatible, so a consumer may use either. No behavior changed — the field was already being sent; this corrects the example to describe it, following the same "code is correct, doc's example was incomplete" precedent as **CAT-D8**. |
| 1.6 | 2026-08-17 | Two more reconciliations against the shipped `internal/adapter/outbound/metrics` package: (1) **§13.2** named a single `catalog_admin_cache_hit_ratio{key}` gauge that was never built; the shipped design instead emits `catalog_admin_cache_hits_total{key}`/`catalog_admin_cache_misses_total{key}` and derives the ratio via a one-line PromQL query, since a third gauge alongside two counters already carrying the same information would just be redundant series to keep in sync — this document's bullet is corrected to describe that design, with the PromQL derivation spelled out. §13.4's dashboard panel and §16.3's scaling-trigger table, which both say "cache hit ratio" as a monitoring concept rather than a specific metric name, needed no change. (2) **§4**'s package-layout diagram still said `catadmin_* Prometheus counters` — a leftover from before the prefix was corrected to `catalog_admin_` (this document's own convention since v1.0); updated to match. No behavior changed in either case. |
| 1.7 | 2026-08-17 | **§20**'s `duplicate_code` row now documents a pre-existing wire-shape quirk: the response body's `error` field reads the generic sentinel `"conflict"` while `code` carries the more specific `"duplicate_code"` — the only entry in this table where the two disagree, because a handler-level sub-code (`WithDetails`) overwrites `code` after `error` has already been set from the sentinel alone. Not introduced by this document's reconciliation passes (v1.4–v1.6) and not fixed in code here; added new open-question entry **CAT-Q6** (§19, Group D) to track whether the same asymmetry exists at other `WithDetails({"code": ...})` call sites and whether it's worth a small code fix later. No behavior changed. |
| 1.8 | 2026-08-17 | Unlike v1.4–v1.7 (doc-only), this revision follows an actual code fix: `errorResponseWithDetails` (`internal/adapter/inbound/http/middleware.go`) now re-syncs `error` to the final, post-`WithDetails` `code` for every error response, closing v1.7's `duplicate_code` quirk and the equivalent `invalid_uuid` case (`parseUUIDParam`, over the `validation_error` sentinel) found in the same pass — both previously left `error` on the generic sentinel. Fixed once at the shared envelope builder rather than per call site. **§20** dropped the quirk note from `duplicate_code`'s row (no longer true) and gained a table-level note explaining what was fixed and why; **CAT-Q6** (§19) is resolved and folded into new decision-register entry **CAT-D9** (§14) rather than left open. A regression test (`TestHandleError_SubCodeOverride_SyncsErrorField`) covers both cases going forward. |
| 1.9 | 2026-08-18 | A follow-up audit against the code shipped through v1.8 found two more gaps, one doc and one code: (1) **§10.7/§18.4** still described the audit trail (added at v1.4's HIGH-severity gap fix) as shipping "to the platform's Audit Log service... via whatever synchronous or async audit-write path the shared `platform-gincommon` middleware already provides." Checked against the HLD directly (`iam-hld-tender-saas-v1.41.md`): the Audit Log Service is real (§5.7 — its own database, replicas, SNS-consumer architecture) and its §9.4 catalog-scope note names a "direct audit write" category (`TenantSettingChanged` and siblings) that CAT-1/2/5 belongs to by the same pattern — but no LLD on the platform specifies that mechanism's actual contract, and no `iam-audit-log` repository exists to call. Cross-checked against `org_membership_lld_5.md` (the platform's most mature, self-audited LLD, which documents three outbound client ports in full and explicitly audited port-completeness in its own rev 1.25) — it too has no audit client despite referencing `TenantSettingChanged` audit entries dozens of times, confirming this is a platform-wide gap, not one specific to this document. §10.7 is corrected to describe the shipped `audit_log` table as a durable **interim** mechanism pending that contract, not a claim of integration with a service nothing yet calls; §18.4's retention-table owner column corrected to match; new decision-register entry **CAT-D10** (§14) records the full reasoning. **§12.4** ("no ledger tables here") was also stale now that `audit_log` is exactly such a table — corrected to say so, with no retention/pruning job defined yet (flagged, not resolved). (2) **§11.1**'s failure-matrix claim that a cache `DEL` failure on write is "logged error, post-commit" was not true — `valkeyadapter.Cache.Delete` (`internal/adapter/outbound/valkey/cache.go`) silently discarded the error. Fixed in code: `Delete` now logs the failure (still advisory — the caller continues to swallow it, self-heals within the TTL, CAT-FAIL-1) so §11.1's claim now holds; covered by `TestCache_Delete_FailureIsLogged`. |
| 1.10 | 2026-08-18 | **Reversed v1.9's local `audit_log` table.** After documenting it as an interim mechanism pending the real Audit Log Service's direct-write contract (v1.9, CAT-D10), reconsidered and removed it entirely — `internal/adapter/outbound/postgres/migrations/000004_audit_log.*.sql`/`000005_audit_log_grants.*.sql`, `AuditRepository`/`AuditEntry`, the `recordAudit` calls in `DepartmentService`/`PlanService`, the `catalog_admin_audit_write_failures_total` metric, and the `RequestID`/`TraceID` fields added to `requestctx.RequestContext` solely to feed it (`internal/core/service/*.go`, `internal/adapter/outbound/metrics/metrics.go`, `pkg/requestctx/context.go`, `internal/adapter/inbound/http/middleware.go`) are all gone; `main.go`/`test/e2e/harness_test.go`/unit-test fakes reverted to their pre-audit constructor signatures. Rationale: an interim table built against no known contract risks being the wrong shape once the Audit Log Service's real ingest contract is specified, and this document's job is to describe what's actually integrated, not paper over a platform-wide gap (no service, including O&M, has a specified path to the Audit Log Service) with a one-off local table. **§10.7** rewritten to describe the gap directly rather than claim a mechanism (interim or otherwise) that doesn't exist; **§12.4**/**§18.4** reverted to their pre-v1.9 text; **CAT-D10** (§14) revised to record the decision *not* to build a local stand-in, with reasoning; new open item **CAT-Q7** (§19, Group D) tracks this until the Audit Log Service's contract exists. CAT-1/CAT-2/CAT-5 writes are, once again, covered only by structured request logging — this is the original HIGH-severity gap from the first audit pass (v1.4), now knowingly left open rather than papered over, with the reasoning for that choice on record. |
| 1.11 | 2026-08-18 | A combined production-readiness and follow-up LLD reconciliation pass. **Doc fixes:** (1) **§18.1** still said "this service's audit trail," a leftover from before v1.10 removed it — now says only "structured logs," cross-referencing §10.7/CAT-D10 instead of contradicting them within the same document. (2) **§13.5**'s alert table gained a "Shipped as" column mapping each condition to its actual alert name (or explaining why none exists yet) — the readyz-failing alert ships as `IAMCatalogAdminDown`'s scrape-absence check (the same proxy every sibling service in this platform uses; checked `iam-group-mapping`'s alert set directly — none alert on `/readyz` via a distinct mechanism), and the CAT-I1/CAT-I2 error-rate alert is newly shipped this revision (see code fixes below) rather than still-missing. (3) **§17.2** claimed `testcontainers` for both Postgres and Valkey; corrected to describe the actual `testcontainers`-for-Postgres/`miniredis`-for-Valkey split, with a note on why `miniredis` (real wire-protocol server, not a mock) is an equally valid integration-test substrate. (4) **§15** gained an explanation for why `migration.wave1SoakMinReleases`/`featureFlags.webhookInvalidation` have no code representation — both configure a migration phase/feature that hasn't executed/been built yet, so there's nothing yet to consume them; this was previously undocumented, reading as an oversight rather than a deliberate sequencing fact. **Code/config fixes** (`iam-catalog-admin`): added `IAMCatalogAdminInternalErrorRate` (both `deploy/monitoring/app-alerts.yml` and `deploy/helm/templates/prometheusrule.yaml`) — CAT-I1/CAT-I2-scoped, `catalog_admin_requests_total{route=~"/api/v1/internal/.*"}`, >10%/5m, matching §13.5 exactly; `valkey/cache.go`'s `Delete` and `middleware.go`'s unhandled-500 log line now route through a structured logger (`SetLogger`, installed from `main.go`) instead of stdlib `log.Printf`, falling back to `log.Printf` only if `SetLogger` was never called — `middleware.go` additionally attaches `trace_id`/`request_id` via `gincommon`'s own `*gin.Context` helpers (it has one); `cache.go` deliberately does not attempt the same, since those helpers require a `*gin.Context` this lower adapter layer never has, and reaching for the raw OTel API directly to reconstruct one for a single advisory log line wasn't judged worth a new import in an otherwise dependency-light package; `validateRequiredEnv` now enforces `PG_SSLMODE != disable` in production/staging, mirroring the existing Valkey `rediss://` check (previously Postgres TLS was a Helm-default convention only, not code-enforced); the two top-level server goroutines in `main.go` now `recover()` and log-then-exit on panic instead of relying on the Go runtime's unstructured crash. New tests: `main_test.go` (7 cases, first tests for the `main` package), `TestHandleError_GenericFallback_UsesStructuredLoggerWhenSet`, `TestCache_Delete_FailureUsesStructuredLoggerWhenSet`. No behavior change to the request/response contract in any of this — purely observability, defense-in-depth, and documentation accuracy. |
| 1.12 | 2026-08-18 | A follow-up pass, prompted by a fresh production-readiness and LLD-vs-code re-audit against v1.11's own changes. **Test fix:** `TestRequestMetricsMiddleware_RecordsRouteAndStatus`/`_RecordsErrorStatus` (`internal/adapter/inbound/http/request_metrics_test.go`) asserted an absolute counter value against `catalog_admin_requests_total`, a package-level global not reset between test invocations — harmless under default CI (`-count=1`) but would flake under a repeated run (`-count=N>1`). Now assert a before/after delta instead. **Doc fixes:** (1) **§19** still said the decision register ran "CAT-D1 through CAT-D7"; corrected to "CAT-D1 through CAT-D10" (three entries had been added since that line was last touched). (2) **§20**'s error taxonomy gained six real, client-facing codes `domainErrorStatus` (`middleware.go`) has mapped all along but this table never listed — `validation_error`, `invalid_uuid`, `missing_identity_headers`, `insufficient_role`, `db_unavailable`, `dependency_unavailable` — the same class of gap `duplicate_code` was at v1.4, just not caught for these until now; also added an explicit note that `cache_unavailable` is deliberately *not* listed, since it's declared and status-mapped but never actually constructed anywhere (cache failures are advisory, CAT-FAIL-1, and never surface as a client error). (3) **§9**'s claim that "CI verifies [`catalog_admin_app` has no `BYPASSRLS`] the same way MIG-3/MIG-5 verify it for O&M" was aspirational — no test or CI job in this repository actually checked this. **Code fix, not just a doc fix**: added `TestRoles_AppRoleHasNoBYPASSRLS` (`test/e2e/roles_test.go`), mirroring O&M's own `TestRLS_Case1b_AppRoleHasNoBYPASSRLS` — queries `pg_roles.rolbypassrls` against a real Postgres testcontainer; runs automatically under the existing `make test-ci`/`./test/e2e/...` CI gate with no pipeline changes needed. Verified passing live against a real container before merging. §9's text updated to point at this test by name instead of a vague cross-service comparison. |
| 1.13 | 2026-08-18 | **§12's migration-status claim was badly stale, discovered during a cross-service alignment check against `iam-org-membership`'s actual shipped code (not its own docs).** This document (and `MIGRATION_RUNBOOK.md`/`IMPLEMENTATION_GAP_ANALYSIS.md`) said "Phases 2 through 7 have not been executed... this service is not yet receiving production traffic." That was false: O&M's `cmd/server/main.go` states the cutover completed and this service is sole writer; O&M's migration `000013_drop_catalog_tables.up.sql` drops both tables and their four FKs; `operator_service.go` retains only O-4/O-7 (O-1/O-2/O-3/O-5/O-6 are gone, not disabled); no `department_repository.go`/`plan_repository.go` remain in O&M's outbound/postgres. **§12** rewritten to describe all four steps as complete (retained as historical record, not a pending plan), with the critical operational consequence made explicit: O&M now has **no local fallback** — an outage here coinciding with an empty/expired `om:departments`/`om:plans` cache (past the 24 h stale-if-error ceiling) is a hard failure for O&M's writes, not a degraded one, a fact the previous "not yet in production" framing actively obscured. §13.4's "Migration Soak" dashboard bullet and §13.5's `410 Gone` alert row updated to say the soak completed and the routes it watched were removed entirely, not merely retired-and-kept. §15's `wave1SoakMinReleases` explanation updated to match (the soak ran without ever needing this key externalized). `MIGRATION_RUNBOOK.md`'s header and per-phase status updated to ✅ throughout, distinguishing directly-verified phases (1, 4, 5, 6, 7 — each cites the specific O&M code/migration confirming it) from phases inferred complete by logical necessity (2, 3 — no direct artifact, but required precursors to what's confirmed). `IMPLEMENTATION_GAP_ANALYSIS.md`'s migration-plan section and CAT-I1 row updated to match. No code changed in this repository — this was purely a correction to what this document (and its companion files) claimed about a fact entirely outside this repository's own boundary. |
| 1.14 | 2026-08-18 | A shared-library reuse audit (`platform-gincommon v1.2.0`/`platform-pgcommon v1.1.1`, prompted by an explicit `go.mod` line review) found real duplication — this service was hand-rolling logic both libraries already provide. Two code fixes, both the more ambitious of the options presented, per explicit instruction: (1) **`pgcommon.ConfigFromEnv()` adopted** (`cmd/catalog-admin-config/main.go`) in place of a hand-rolled `PG_*` env-parsing block that had a real bug — `strconv.Atoi(PG_MAX_CONNS)`'s error was discarded, silently defaulting to a broken `0` on any malformed value instead of failing loudly. `ConfigFromEnv` returns `[]ConfigWarning` instead; a new `validatePostgresConfig` (replacing the Postgres-specific half of `validateRequiredEnv`) logs every warning unconditionally and escalates `PG_SSLMODE`/`DATABASE_URL` insecure-config warnings to a startup panic only in `production`/`staging`, preserving the prior fail-fast posture. Checked all six IAM services before deciding — **none** currently call `ConfigFromEnv` (only referenced in `iam-org-membership`'s own docs, never its code); this document's Wave-1 service adopts it first rather than waiting for platform-wide convention. `internal/adapter/outbound/postgres/db.go`'s `DSNFromEnv`/`envOrDB` are gone; `ApplyStatementTimeout`/`MigrationDSNFromEnv(appDSN)` remain as this service's own thin helpers layered on the `pgcommon`-resolved DSN, since `PG_STATEMENT_TIMEOUT` and PgBouncer-bypass routing aren't `pgcommon` concerns. Discovered along the way: `pgcommon`'s own env parsing rejects `PG_MIN_CONNS=0` as invalid (not just empty), so the previously-shipped `values.yaml`/`.env-example` explicit `PG_MIN_CONNS: "0"` would have logged a warning on every startup and silently become `2` — removed the explicit override in favor of `pgcommon`'s own default, with an explanatory comment in both files. (2) **Hand-rolled Postgres error matching replaced with `pgcommon.IsUniqueViolation`/`IsCheckViolation`/`ConstraintName`** — `department_repository.go`'s `Insert` (unique-violation → `409 duplicate_code`) and `department_service.go`'s `Patch` (check-violation → `422 system_department_cannot_be_retired`/`422 system_name_immutable`) now match structurally via `errors.As`-backed helpers instead of a local `isCheckViolation`/`contains`/`indexOf` string-search set (deleted entirely, along with its now-dead test file). `chk_system_department_name_immutable`'s trigger (`prevent_system_department_name_change`) previously raised a bare `RAISE EXCEPTION` with no SQLSTATE/constraint metadata, making it unmatchable by anything other than a message substring; new migration `000004_department_name_immutable_errcode` gives it `ERRCODE = 'check_violation'` (SQLSTATE 23514, the same symbolic name `iam-org-membership`'s own `000007_pending_invitations_expiry_guard` uses for an equivalent trigger-raised check) plus a synthetic `CONSTRAINT`/`DETAIL`, so `pgcommon.ConstraintName(err)` resolves it exactly like a real CHECK constraint. §4.1/§4.3/§4.3.1/§4.3.2 (Shared library dependencies/integration scope) updated to name every newly-adopted symbol explicitly — the integration diagram no longer just gestures at "pg-error helpers." Also swapped the hand-reimplemented `/healthz` body (`{"status":"ok"}` written by hand in `router.go`) for `gincommon.HealthHandler()` directly, found in the same audit pass; §4.3.1 now documents this by name. All changes verified: `go build`/`go vet ./...`/`go vet -tags e2e ./...`, `go test ./... -race`, the full live `-tags e2e` suite (39 tests), and manual Docker-based smoke tests of both the `ConfigFromEnv` startup path and the new migration's trigger behavior against real Postgres/Redis containers. No wire-contract change — every fix is internal to how an already-correct outcome is produced. |
| 1.15 | 2026-08-18 | A fresh full-document reconciliation pass (all 22 sections) against v1.14's own code found one self-inflicted doc bug plus three new gaps. **(0) Revision history ordering bug:** v1.14's entry had been inserted *before* v1.13's in this table (both share the 2026-08-18 date) — corrected to ascending version order; no content changed in either entry. **(1) Real code fix:** `cmd/catalog-admin-config/main.go`'s `CATALOG_TTL_SECONDS` parsing (`catalogTTLSeconds, _ := strconv.Atoi(...)`) still discarded its parse error — the identical bug class v1.14 had just fixed for `PG_MAX_CONNS` via `ConfigFromEnv`, two lines above in the same function's own explanatory comment. Blast radius was contained (`WithCacheTTL` already ignores `d <= 0`, silently falling back to the 60 s default), but it contradicted §15's "configuration is validated at startup, failing fast on an invalid... value" claim. Fixed: a parse failure now logs a warning (value + error) and falls back to 60 s explicitly, rather than silently discarding the error — matching the warn-not-panic treatment appropriate for a low-stakes cache TTL (unlike Postgres config, which fails fast in prod/staging). **(2) Doc fix:** §20's Appendix A JSON example showed only `error`/`status`/`trace_id`/`request_id`, omitting `code` and `message` — both of which `errorResponseWithDetails` (`middleware.go`) unconditionally includes on every error response, and both of which §20's own prose two paragraphs later assumes exist ("every code sets `error` and `code` to the same value"). Added both fields to the example. **(3) Doc fix:** §9 said write grants were split across "migration/app roles" (plural); the actual grants (`000003_roles_grants.up.sql`) use a single `catalog_admin_app` role for both, with the migration's own comment explaining why no split exists ("no cross-tenant data exists to read around") — corrected to describe the single-role design accurately, including the withheld `DELETE` grant. **(4) Doc fix:** §13.5's closing paragraph named only 2 of the 5 non-table-scoped alerts that exist in `deploy/monitoring/app-alerts.yml` (omitting `IAMCatalogAdminReplicasMissing`/`HighLatency`/`CriticalLatency`) — expanded to list all five explicitly. Everything else audited clean this pass: §5's DDL (departments/plans, all four triggers) matches the shipped migrations byte-for-byte; §13.2's five metrics match `metrics.go` exactly (names, labels, and the Summary-vs-Histogram "quantile" choice); §13.5's `IAMCatalogAdminInternalErrorRate`/`IAMCatalogAdminOptimisticLockConflicts` alert expressions match `app-alerts.yml` exactly; §16.1's 2-replica claim matches `values.yaml`; §17.2's testcontainers/miniredis split and §9's `TestRoles_AppRoleHasNoBYPASSRLS` claim both confirmed present; the CAT-I1/CAT-I2 Swagger `@Router` paths (which look prefix-free) resolve correctly via `swagger_info.go`'s `@BasePath /api/v1`, no bug there. Verified: `go build`/`go vet ./...`, `go test ./... -count=1`. |
| 1.16 | 2026-08-18 | **Both findings in an external gap-analysis report (GAP-01, GAP-02) checked directly against this document's and the shipped code's *current* state and confirmed false positives — recorded here so a future gap-analysis pass finds this reconciliation on record instead of re-flagging the same stale claims.** **GAP-01 ("LLD uses `catadmin_*` metrics, code uses `catalog_admin_*`; align on one name"):** false. §13.2 (above) and `internal/adapter/outbound/metrics/metrics.go` have both used the `catalog_admin_` prefix exclusively since **v1.6** (2026-08-17) — a repo-wide grep for `catadmin_` across every `.go` file returns zero matches, and the only occurrence of `catadmin_` anywhere in this document is v1.6's own revision-history entry, which describes a §4 package-layout typo *already fixed* that revision. The gap traces to a stale external gap-analysis snapshot taken before v1.6's fix, not a live discrepancy. No document or code change needed. **GAP-02 ("LLD requires audit entries for CAT-1/CAT-2/CAT-5 but no audit mechanism exists; implement it or mark it pending"):** also false — the second of those two options (mark it pending) has been done since **v1.10** (2026-08-18) and remains true today: §10.7 states plainly that "this service does not build a local stand-in for that mechanism," **CAT-D10** (§14) records the full platform-wide-gap reasoning (no Audit Log Service ingest contract exists anywhere on the platform, cross-checked against `org_membership_lld_5.md` directly), and **CAT-Q7** (§19, Group D) tracks it as an explicit open item with a stated revisit trigger. Code confirmed to match: no `audit_log` table, `AuditRepository`, or `recordAudit` call exists anywhere in the repository (removed at v1.10, per that entry). Both gaps were verified directly against source — this document's live text and a repo-wide code grep — not re-asserted from the external report. No section content changed; this entry exists purely as the on-record verification trail. |
| 1.17 | 2026-08-18 | **Closed a real (not stale) gap from the same external gap-analysis report: GAP-04 ("no `go-arch-lint` CI gate enforces the hexagonal architecture boundary §4.2 describes").** Unlike GAP-01/GAP-02, this one was accurate — §4.2 itself already said as much ("Not yet enforced by a `go-arch-lint.yml` CI gate ... currently enforced by code review only"). Closed by actually adding the gate, mirroring `iam-org-membership`'s own: new `.go-arch-lint.yml` (eight components — `domain`, `port`, `service`, `requestctx`, `observability`, `adapters_inbound`, `adapters_outbound`, `docs_swagger`, `cmd` — with `mayDependOn` rules encoding exactly §4.2's four bullets), `.github/scripts/arch-lint.sh` (installs `go-arch-lint@v1.15.0` if missing, then `go-arch-lint check`), wired into `validate-test.yml`'s `test` job right after the coverage-report upload. Verified three ways before merging: (1) `go-arch-lint check --project-path .` passes clean against the current tree; (2) a throwaway violation (`internal/core/domain` importing `internal/adapter/outbound/postgres`) was injected and confirmed the linter actually fails on it, then reverted — proving the gate isn't vacuously passing from a misconfiguration; (3) the workflow YAML parses and the new steps mirror this repo's own existing action-version pins (`actions/cache@v6.1.0`, matching `ci.yml`/`release.yml`, not `iam-org-membership`'s older `v6.0.0`). §4.2's bullet rewritten from "not yet enforced" to describe the live gate. No other section needed a change — §4.2's four dependency rules were already accurate; only the enforcement-mechanism claim was stale. |
| 1.18 | 2026-08-19 | Resolved GAP-03 (real, code+doc fix) and closed out GAP-05 (inapplicable — documented, not implemented), both from the same external gap-analysis report as GAP-01/02/04. **GAP-03 ("§20 doesn't document `code`/`message`/`details` fields present in actual error responses"):** partially stale — `code`/`message` were already added to §20's example at v1.15 — but the `details` half was real, and worse than the finding stated: `ErrorResponse.Details []ValidationError` (`internal/adapter/inbound/http/dto.go`) was **dead** — every `newErrorResponse` call site passed `nil` for it, so Swagger advertised a nested `details: [{field, code, message}]` array that no response ever actually sent. What a client actually receives for e.g. `optimistic_lock_conflict` is a flat top-level `record_version` field, merged on by `errorResponseWithDetails` (`middleware.go`) from a handler/service's `domain.DomainError.WithDetails(map[string]any{...})` call — never nested. **Code fix:** removed the dead `Details`/`ValidationError` fields from the DTO and the now-unused `details` parameter from `newErrorResponse` (9 call sites in `middleware.go`, 3 in `errors_test.go` simplified); regenerated Swagger (`make swag`) — `http.ValidationError` no longer appears in `docs/swagger/*`. Also simplified `test/e2e/department_patch_test.go`'s `TestPatchDepartment_OCCResponse_IncludesVersionInfo`, which defensively checked both a top-level and a nested `details.record_version` (the nested branch could never fire — confirmed dead once the mechanism was traced). **Doc fix:** §20 gained an "Extra field(s)" column across its whole error-code table, an explanation of the flat-merge mechanism with a real example, and a note distinguishing genuine extra fields (`optimistic_lock_conflict`→`record_version`, `field_immutable`→`field`, `system_name_immutable`→`field`, `invalid_feature_value`→`key`) from `WithDetails` calls that only override the `code`/`error` sentinel (`invalid_uuid`, `duplicate_code`, and `no_mutable_field` — the last one redundantly, since `ErrNoMutableField`'s own `.Code` already reads `no_mutable_field`, so its `WithDetails` call overrides `code` to the value it already had; noted rather than left as an unexplained oddity). **GAP-05 ("no snapshot test for `planDefaults()`"):** does not apply to this service — `planDefaults(plan)` is, per this document's own **§21 glossary**, "owned by Core" (`iam-org-membership`), not implemented here; a repo-wide grep confirms zero occurrences in this codebase. Separately, the test §17.3 actually specifies was explicitly scoped as a **one-time** pre-cutover gate ("run once, in staging... before the Wave-1 write cutover proceeds") — and per **v1.13**, that cutover has already completed (verified directly against `iam-org-membership`'s shipped code: local `department_repository.go`/`plan_repository.go` removed, cutover-complete state in `cmd/server/main.go`). No document or code change needed for GAP-05; recorded here as verified-inapplicable for the same reason GAP-01/GAP-02 were recorded rather than silently dropped. **Root cause across all five gaps, confirmed by inspection:** the external report's own header states it reviewed LLD **v1.3** (2026-08-13); this document is now 15 revisions and 6 days ahead. Verified after the GAP-03 code changes: `go build`/`go vet ./...` (default/integration/e2e tags), `go-arch-lint check` clean, `make swag` produces no further drift, full `make test-ci` (unit + postgres + e2e, `-race`, merged coverage) passes with zero failures. |
| 1.19 | 2026-08-19 | Partially closed GAP-07 ("required Grafana dashboards are not present in the repository"), from the same external gap-analysis report. Real, but only one-third of it was this repository's to close: §13.4 already documented that **Consumer Health** is sourced from `iam-org-membership`'s/`iam-group-mapping`'s own metrics (not buildable here — the same cross-repo boundary as GAP-06) and that **Migration Soak** is retired (the routes it would watch no longer exist in Core at all — building it now would chart a metric for data that will never appear, the same "moot" pattern as GAP-05). Checked every sibling IAM service repo and the wider platform tree directly: zero Grafana dashboard JSON exists anywhere on this platform, so this isn't "behind its peers" — there was no existing convention to mirror. **Shipped:** `deploy/monitoring/dashboards/catalog-admin-requests-writes.json` — the "Requests & Writes" dashboard, panels for request rate/latency by route (`catalog_admin_requests_total`/`catalog_admin_request_duration_seconds`), `cat:departments`/`cat:plans` cache hit ratio (the same PromQL derivation §13.2 already specifies), writes by table/op, and optimistic-lock-conflict rate by table (the same expression `IAMCatalogAdminOptimisticLockConflicts` uses) — every query sourced from a metric this service emits on its own `/metrics` port, no cross-service data. A companion `README.md` in that directory records the scope decision so a future reader finds the reasoning next to the artifact, not just in this revision-history entry. **Verified for real, not just schema-valid JSON:** imported against a live Grafana 11.2.0 instance via `POST /api/dashboards/import` with a real Prometheus datasource registered — confirmed all 9 panels (3 row headers + 6 query panels) land with their queries intact and the `${DS_PROMETHEUS}` templated input correctly resolved to the datasource's UID, before being committed. §13.4 updated to point at the shipped file and this directory's `README.md`. |
| 1.20 | 2026-08-19 | Follow-up prompted by a direct file-level comparison against `iam-user-profile/deploy/monitoring/` (requested after GAP-07's fix, to check whether that sibling's monitoring config revealed anything else missing here). That directory has two files this repository doesn't: `prometheus-adapter-rule.yaml` (maps the gincommon HTTP request counter, now `platform_http_requests_total`, to a custom `http_requests_per_second` metric so the HPA can scale on request rate) and `schema-registry-alerts.yml` (alerts on `glue_schema_registry_*`/`glue_schema_version` metrics from that service's own AWS Glue Schema Registry CI pipeline). Checked both against this document directly: **neither applies**, and for reasons this document already establishes elsewhere — `schema-registry-alerts.yml` has nothing to alert on, matching §10.5's existing "no registry entry exists for this service" statement (this service publishes no events, has no `internal/eventschema/`, no `api/asyncapi.yaml`); `prometheus-adapter-rule.yaml`'s RPS-based custom-metric scaling isn't in this document's scaling design at all — §16.3 specifies CPU/memory-only triggers and explicitly frames this service's scaling story as "the simplest in the IAM stack," and the shipped `deploy/helm/templates/hpa.yaml` already matches that (CPU 70%/memory 75%, no custom metrics). Both §10.5 and §16.3 gained a short cross-reference note recording this comparison and its outcome, so a future gap-analysis diffing this repository's `deploy/monitoring/` against a sibling's doesn't re-flag either file as missing. No code or config change — both absences were already correct. |
| 1.21 | 2026-08-19 | **Self-audit, not from the external report** — prompted by "any more gaps?" after closing GAP-01 through GAP-05/GAP-07. Checked §4.1's pinned versions and §4.3's integration-scope text directly against the current `go.mod` and code, since two earlier sessions in this document's own history (the `platform-gincommon`/`platform-pgcommon` alignment work, predating the external gap-analysis report entirely) had bumped both libraries and adopted new integration points without the resulting drift being folded back into this document — the exact failure mode this document's own reconciliation-pass convention exists to catch. Found: (1) **§4.1's pinned versions were stale** — showed `platform-gincommon v1.2.0`/`platform-pgcommon v1.1.1` (the versions as of v1.14's audit), while `go.mod` has carried `v1.3.0`/`v1.2.1` since before this session's GAP work began; corrected. (2) **§4.3's Mermaid diagram and prose were missing two integration points** that exist in code but were never documented: `gincommon.MetricsRegisterer()`/`MetricsConstLabels()` (v1.3.0+), used by `internal/adapter/outbound/metrics.Register` so this service's own `catalog_admin_*` business metrics share gincommon's registerer and `{service, version}` const labels instead of registering against the bare default registry — §4.3.1 gained a paragraph, the diagram gained a `METRICS` node and edge; and `pgcommon.Config.Logger`/`migrate.Runner.Logger` (v1.2.0+, typed against the new public `pkg/domain.Logger`), wired via `internal/adapter/outbound/postgres.NewDomainLogger` so slow-query and migration-step logs flow through this service's structured logger instead of being silently dropped — §4.3.2 gained a paragraph, the diagram gained a `MAIN`→`PGC` edge. Checked and found clean this pass: §12/§13/§16/§20 (no further staleness from this session's other code changes — `RedirectTrailingSlash=false` and the `sync.Once`-guarded metrics `Register` are implementation details this document doesn't describe at that granularity, and neither contradicts anything it does claim); no trailing-slash or Go-toolchain-version claim exists anywhere in this document to go stale in the first place. No code change — doc-only, correcting drift this document's own text had fallen behind on. |
| 1.22 | 2026-08-20 | **Real code bug found by a direct Swagger-vs-code-vs-LLD cross-check** (prompted by a request to verify AsyncAPI/Swagger alignment; AsyncAPI was confirmed N/A and unchanged, §10.4). Compared the generated `docs/swagger/swagger.json`'s per-route response-status list against every handler's actual middleware chain and this document's own §6 endpoint catalogue. Found: **8 of this service's 9 authenticated routes were missing `@Failure 401` in their Swagger annotation** — only `DepartmentHandler.List` (`GET /departments`) had it. Every one of those 9 routes sits behind the identical `gincommon.ProtectedMiddlewares`-based identity-header check (`router.go`'s `protected` middleware slice, applied at the `v1` group level, before any role-specific check) — so all of them can return `401 missing_identity_headers`, not just the one that documented it. Confirmed this wasn't theoretical: `TestCreateDepartment_NoIdentityHeaders_Returns401`, `TestDeleteDepartment_NoIdentityHeaders_Returns401`, `TestPatchDepartment_NoIdentityHeaders_Returns401`, `TestListPlans_NoIdentityHeaders_Returns401`, `TestPatchPlan_NoIdentityHeaders_Returns401`, and `TestGetDepartment_MissingTenantID_Returns401` (`test/e2e/`) all already exercise this path and pass — the code was correct, only the Swagger contract was incomplete. **Fixed:** added `@Failure 401 {object} ErrorResponse` to `DepartmentHandler.Get/Create/Patch/DeleteBlocked`, `PlanHandler.List/Get/Patch`, and `InternalHandler.Departments/Plans` (`internal/adapter/inbound/http/*.go`); regenerated Swagger. Separately verified: the CAT-I1/CAT-I2 response shapes Swagger generates (`InternalDepartmentsResponse`'s `departments`/`as_of`, `InternalPlansResponse`'s `plans`/`record_versions`, `DepartmentResponse`/`PlanResponse`'s field sets) match §7.1/§7.2's own JSON examples exactly — no drift there. Verified: `go build`/`go vet ./...`, `go-arch-lint check` clean, full unit suite, and `make test-ci` (unit + postgres + e2e, `-race`, merged coverage). |
| 1.23 | 2026-08-20 | **Self-audit, not from the external report** — prompted by "any more gaps?"; three independent, section-scoped passes (§4–9, §10–14, §15–22) each re-verified every claim directly against the current code rather than trusting this document's own "verified clean" history, with the highest-value findings spot-checked a second time (including reading the vendored `platform-gincommon@v1.3.0` module source directly) before acceptance. Found and fixed seven genuine doc-only discrepancies, plus recorded two accepted-as-is design tensions as new decision-register entries. All doc-only; the one code touch is a comment correction, not a behavior change. **(1) §6's CAT-3 row's `Auth` column showed `—`,** implying `DELETE /api/v1/operator/departments/:id` has no role gate ahead of its 405 — but `router.go:277-280` puts `DeleteBlocked` under `RequireOperatorRole()` plus an in-handler `requireOperator` re-check (`department_handler.go:199`), identical to CAT-1/2/4/5; confirmed live via `TestDeleteDepartment_NoIdentityHeaders_Returns401`/`_NoRoles_Returns403`. The row also contradicted this document's own §20 `insufficient_role` entry, which already lists CAT-3 among the `platform_operator`-gated routes. Corrected to `platform_operator`. **(2) §20's error taxonomy was missing two real, reachable codes** — `unsupported_media_type` (415, `RequireJSONContentType`, `middleware.go:99`) and `request_entity_too_large` (413, the 1 MB body cap, `middleware.go:202`) — making its own closing claim ("no other code has drifted") false; added both rows. `router.go:111`'s comment on the body-cap check cited `"LLD §20 CA-SEC-01"`, a decision ID that appears nowhere in this document (confirmed by a full-document grep) — corrected the code comment to cite the new §20 row directly instead of a phantom citation. **(3) §4's package-layout diagram listed a top-level `internalapi (routes)` package that was never built** (`find internal -maxdepth 2 -type d` shows only `internal/core`/`internal/adapter`) — CAT-I1/CAT-I2 are handlers in the same `adapter/inbound/http` package as every other route (`internal_handler.go`), not a separate package; diagram corrected. **(4) §13.3's "never a tenant ID, since this service has none to carry" claim is false** — checked directly against the vendored `platform-gincommon v1.3.0` source (`internal/adapter/inbound/http/middleware/logging.go`): `IdentityBridgeMiddleware` (`middleware.go:44-72`, this repo) requires a valid `x-tenant-id` header, 401'ing if it's absent or malformed, and gincommon's own shared logging middleware then logs that header, unredacted, as `tenant_id` on every request line — even though nothing in this service ever reads the parsed value afterward (confirmed: `grep -rn "\.TenantID\b"` finds only the one parse site). Corrected §13.3 to state this precisely; see new **CAT-D12** (§14) for why the header is required at all despite being unused. **(5) §19's CAT-Q1/CAT-Q2 (Group B) were still `Status: Proposed`** for confirmation gates ("before their cache-population code is implemented," "before the Contract step is scheduled") that §12 has, since v1.13, described as already executed — unlike the parallel §13.4 dashboard panel and §13.5 alert row, which were explicitly relabeled "retired"/"moot" in that same correction, these two were never reconciled. Restatused to record that the gate they were tracking has already passed with no record of the explicit confirmation they sought, rather than reading as a still-pending precondition to a step that hasn't happened yet. **CAT-Q3** (Group A) restated on the same basis: the mechanism it seeks sign-off for was already the one used in Contract's actual execution; the open half is now only Document 1's traceability sign-off, not an implementation blocker. **(6) §22's runbooks C.1 and C.3 read as live procedures for a migration window §12/§13.5 already say has closed** (the `410 Gone` soak-monitoring runbook and the pre-Contract rollback runbook) — both given the same historical-note treatment already applied to §13.4's Migration Soak dashboard panel. **(7) §15/§22's "secrets: none beyond the standard RDS Postgres connection string" was narrower than the shipped chart** — `values.yaml` also secret-manages `MIGRATION_DATABASE_URL` and `VALKEY_URL` (a Valkey connection string, not Postgres); corrected in both places, with C.4's rotation runbook gaining a Valkey-specific post-rotation verification step it previously lacked. **New decision-register entries** (§14, doc-only, no behavior change — both are the case *for* keeping current behavior as-is): **CAT-D11** records why `/readyz` intentionally fails on a Valkey-only outage even though CAT-FAIL-1 calls the cache "advisory" — an unmonitored, sustained cache outage would otherwise silently amplify load onto Postgres with no external signal until it too degrades. **CAT-D12** records why `x-tenant-id` is required and logged on every request even though this service never consults the parsed value — consistency with every other IAM service's identity-header contract (the gateway always injects it uniformly) was judged worth more than a service-specific carve-out to drop one unused header. Everything else audited clean across all three passes: go.mod versions, the go-arch-lint config and all four dependency rules, migrations 000001–000004 byte-for-byte, the full §6 route table, CAT-I1/CAT-I2 response shapes, cache TTLs/keys/invalidation, §9's grants, §10's event-architecture absence, §11's remaining failure-matrix rows, §12's cutover claims (re-checked against this repo's own code, not just Core's), §13.2/13.4/13.5's metrics/dashboards/alerts, all ten pre-existing CAT-D entries, §15's remaining config keys, §16's replica/HPA figures, §17's testing-strategy claims, §18's GDPR claims (confirmed no orphaned `audit_log` references anywhere), the remaining §19 items (CAT-Q4/Q5/Q7 genuinely still open), the rest of §20's table row-by-row against `errors.go`/`middleware.go`, §21's glossary, and §22's C.2/C.4 procedures. Verified: `go build`/`go vet ./...`, `go-arch-lint check` clean. |
| 1.24 | 2026-08-22 | **Structural realignment to match `iam-lld-user-profile.md`'s section template — no functional/contract change.** Renumbered and regrouped this document's sections to follow that sibling LLD's core outline (§1 Document Overview, §2 Service Responsibilities and Boundaries, §3 Architecture and Package Layout, §4 Data Model, §5 API Contract, §6 Caching Design, §7 Event Architecture, §8 Key Request Flows, §9 Concurrency/Consistency/Failure Handling, §10 Security, §11 Observability), with this service's own extra sections — none of which the smaller `iam-user-profile` needs — retained as later numbered sections in the same style: §12 Decision Register (renamed from "New decision register entries" — a standing register, not just "new" ones), §13 Configuration, §14 Deployment and Scaling, §15 Testing Strategy, §16 Migration Plan, §17 GDPR/Data Lifecycle/Compliance, §18 Open Questions and Sign-off Register, §19–§21 Appendices A–C. **New material added to reach the template's density, all directly derivable from facts this document already stated (no invented requirements, endpoints, or behavior):** a shared request-preamble subsection (§8.4.0, mirroring the template's §8.8.0) factoring out the identity/role-check middleware chain every route already ran through per §10; seven new per-endpoint sequence diagrams (CAT-1, CAT-3, CAT-4, CAT-5, CAT-6, CAT-7, CAT-I2 — CAT-2's write diagram and the CAT-6/CAT-I1 cache-mechanism flowchart already existed and are retained, at §8.4.2 and §8.3 respectively) so every catalogued endpoint has one, matching the template's one-diagram-per-endpoint convention; explicit `4.3 Row-Level Security` / `4.4 Migrations` / `4.5 Triggers` subsections under Data Model — §4.3 states plainly this service has none (§10 already said so; now Data Model says so too, in the slot the template reserves for it); §4.4/§4.5 enumerate only the migrations/triggers this document's own text already names elsewhere (`000001_init_schema`, `000003_roles_grants`, `000004_department_name_immutable_errcode`; `touch_row`, `prevent_department_delete`, `prevent_department_code_change`, `prevent_system_department_name_change`) rather than fabricating a full migration history this document has never independently verified end-to-end. §5's endpoint catalogue reformatted to the template's `# | Method & path | Purpose | AuthZ | Cached` column shape (same nine rows, same facts). §9.1/§9.2 (Optimistic concurrency, Transaction discipline) are new subsections synthesizing facts already stated at the old §6/§20 (the `record_version` field, `409 optimistic_lock_conflict`) and §4.3.2 (`RunInTx`/`withPool`) — no new claim. **Nothing about this service's behavior, contract, schema, or operational posture changed.** Every decision-register entry (CAT-D1–CAT-D12), open item (CAT-Q1–CAT-Q7), error-taxonomy row, requirement ID (CAT-1–7, CAT-I1/I2, CAT-FAIL-1–4, CAT-EVT-1–5), and revision-history entry (v1.0–v1.23, above) is unchanged in substance and locatable in the renumbered document via the mapping table immediately below the Table of Contents. **§-references inside revision-history entries dated v1.0–v1.23 above are deliberately NOT retroactively renumbered** — each cites the section numbers that were current on the date it was written, which is what makes it a historical record rather than a live cross-reference; use the mapping table to resolve an old citation to its current location. No code changed — this revision is markdown-only. |
| 1.25 | 2026-08-25 | **Postgres migrations consolidated from four files into one — pre-production housekeeping, no functional/contract change.** This service has still never been deployed to any environment, so no environment holds an earlier multi-file migration history that needs preserving; `000001_init_schema`, `000002_triggers`, `000003_roles_grants`, and `000004_department_name_immutable_errcode` were merged into a single `000001_init_schema.up.sql`/`.down.sql` containing the schema, seed data, all four lifecycle triggers (including `prevent_system_department_name_change`'s structured `ERRCODE = 'check_violation'`/synthetic `CONSTRAINT` — previously added by the separate `000004` migration, now present from the start), and the `catalog_admin_app` role/grants, in that order. CHANGELOG.md's `[Unreleased]` section was also trimmed to concise bullets in the same pass — no content lost, just condensed (the fuller narrative remains in this document's own revision history and in git history). **§4.4/§4.5 updated** to describe the single consolidated migration instead of four; the package-layout diagram's `migrations/` line and §10.3's citation of `000003_roles_grants.up.sql`'s own rationale comment (now `000001_init_schema.up.sql`) updated to match. Verified: `go build`/`go vet ./...`, a full unit + `-tags=integration` Postgres (via testcontainers) + `-tags=e2e` full-stack (real Postgres+Valkey) run, all green against the consolidated migration. `ARCHITECTURE.md`, `README.md`, and `.claude/*.md` reconciled in the same pass — see their own edit history for specifics (this document doesn't duplicate sibling-doc changelogs). |
| 1.26 | 2026-08-25 | **`test/postgres`/`test/e2e` parallelized — test infrastructure only, no functional/contract change.** All 240 top-level test functions across both packages spin up their own fully isolated Postgres testcontainer (e2e additionally its own `miniredis` instance and `httptest.Server`), but none called `t.Parallel()`, so Go ran them one at a time per package and paid the ~1s-per-test container-boot cost serially — the dominant cost in both suites' wall time. Added `t.Parallel()` to every one of them; verified safe first (no package-level shared state, no fixed ports, no `os.Setenv`, no `t.Run` subtests in either package). Measured on a 10-CPU machine: `test/postgres` 31s → 8s, `test/e2e` 220s → 50s, full `make test-ci` (with `-race`) ≈73s. **§15.2** gained a sentence noting the integration tier runs its tests concurrently. No test assertions, coverage instrumentation, or CI gate behavior changed — `make test-ci`'s merged-coverage output and the ≥98% gate are unaffected (currently 99.6%, per v1.25's own verification). `README.md` and `.claude/CLAUDE.md`/`development-guide.md` updated with the same facts and a troubleshooting note for future tests that forget `t.Parallel()`. |
| 1.27 | 2026-08-25 | **Four historical/superseded root-level docs deleted — documentation-only, no functional/contract change.** `MIGRATION_RUNBOOK.md` (Wave-1 rollout phases — the migration is complete, per the v1.13 correction and §12/§16 of this document), `IMPLEMENTATION_GAP_ANALYSIS.md` (the pre-implementation LLD-vs-O&M gap analysis that drove the original extraction), `EVENT_COMPATIBILITY_REPORT.md` (the point-in-time no-events compatibility check — the underlying fact is restated directly in `ARCHITECTURE.md`'s "Event architecture" section and `.claude/api-and-events.md`), and `O_AND_M_DELTA.md` (the O&M-side integration delta — already applied on that side, per CHANGELOG.md's cutover-complete entry) were all point-in-time artifacts whose content is either fully superseded (the rollout they tracked has finished) or already duplicated in a living document (this LLD's own §12 Migration Plan and §14 Decision Register, and the CHANGELOG). Kept as a durable record only in this document and CHANGELOG.md, rather than four one-off, ungoverned files a future reconciliation pass would otherwise have to keep in sync by hand. **§3's package-layout diagram** and **CAT-D8's (§14) corroborating citation** updated to drop the removed filenames; every cross-reference to them elsewhere in the repository (`ARCHITECTURE.md`, `CACHE_DESIGN.md`, `README.md`, `.claude/CLAUDE.md`/`api-and-events.md`/`flows-and-concurrency.md`) removed or reworded in the same pass — this document's own v1.0–v1.26 revision-history entries that cite these filenames (e.g. v1.13) are left untouched, per this document's own no-retroactive-editing convention: they describe what was true on the date each was written. No code changed. |
| 1.28 | 2026-08-26 | **Two real code fixes found via a fresh shared-library-usage audit (prompted by "check all logs/metrics/traces pass through platform-gincommon" and "all database connection/config/operations pass through platform-pgcommon"), both bringing this service back in line with `iam-org-membership`/`iam-user-profile`'s own patterns. (1) `main.go`'s Postgres DSN assembly applied `ApplyStatementTimeout` unconditionally to `pgcommon.ConfigFromEnv()`'s DSN, including when `DATABASE_URL` was set. `DATABASE_URL` is returned verbatim by `pgcommon` (§9's own prose already said this) and may have no `?` query string of its own, so a `DATABASE_URL` set without one, combined with `PG_STATEMENT_TIMEOUT`, produced a malformed DSN (a stray `db&options=...` instead of `db?options=...`) — untested, since `dsn_test.go` only ever exercised `ApplyStatementTimeout` against a bare DSN, never the `DATABASE_URL`-set case. Fixed by adding `postgres.DSNFromEnv()` (`db.go`) — the same name and behavior as the identical helper already shipping in both sibling repos: skip the `ApplyStatementTimeout` append when `DATABASE_URL` is set, apply it otherwise. `main.go` now calls `pgadapter.DSNFromEnv()` instead of `pgadapter.ApplyStatementTimeout(pgCfg.DSN)` directly. Note this reintroduces a function named `DSNFromEnv` that v1.14's own entry (above) recorded as deliberately removed in favor of a bare `ApplyStatementTimeout` call — that removal is not being reversed in spirit; v1.14 removed a *different*, larger `DSNFromEnv` that hand-assembled the DSN itself (`envOrDB`) before `pgcommon.ConfigFromEnv` existed to do that job. This new `DSNFromEnv` is a thin wrapper *around* `pgcommon.ConfigFromEnv`, only adding the `DATABASE_URL` guard — it does not reintroduce the hand-rolled parsing v1.14 removed. Added `TestDSNFromEnv_DATABASE_URL_TakesPrecedence` (`dsn_test.go`), mirroring `iam-user-profile`'s own regression test of the same name. (2) `newErrorResponse` (`internal/adapter/inbound/http/errors.go`) read the response's `trace_id` field via the raw `go.opentelemetry.io/otel/trace` API (`trace.SpanFromContext(...).SpanContext().TraceID()`) instead of `gincommon.TraceIDFromContext(c)` — the helper `HandleError` (`middleware.go`) already uses for the identical field, and the one `platform-gincommon`'s own tracing middleware actually populates (`c.Set("trace_id", ...)` into the Gin context, per `TraceIDFromContext`'s implementation) — an inconsistency v1.11's entry (above) came close to surfacing (it added the `gincommon` helpers to `middleware.go` specifically) but never checked `errors.go` against. Fixed to call `gincommon.TraceIDFromContext(c)`, matching `middleware.go`; `otel/sdk`/`otel/trace` are no longer direct imports anywhere in this repo (moved to `// indirect` in `go.mod` via `go mod tidy`, pulled in transitively by `platform-gincommon` only). `errors_test.go`'s `TestNewErrorResponse_TraceIDFromSpan` (which fabricated a standalone `sdktrace.NewTracerProvider()` span) replaced with `TestNewErrorResponse_TraceIDFromGinContext`, which stamps `c.Set("trace_id", ...)` directly — the same pattern `middleware_test.go` already used for the equivalent `HandleError` assertion. Both fixes are internal-only; no wire-contract, schema, or observable-behavior change (the DSN bug was latent — no environment has set `DATABASE_URL` without a query string in combination with `PG_STATEMENT_TIMEOUT` yet — and the trace_id fix produces the identical value in the one path that was already covered by a live Gin request going through `TracingMiddleware`). §4.3.2's `pgcommon` integration paragraph and the package-layout diagram (§3) updated to name `DSNFromEnv`. Verified: `go build`/`go vet ./...`, `gofmt -l .` clean, full unit suite green. |
| 1.29 | 2026-09-09 | **Shared-library observability alignment with `iam-org-membership`/`iam-realm-provisioner`** (prompted by "check all logs/metrics/traces pass through platform-gincommon"). Three real gaps vs those siblings, all in `cmd/catalog-admin-config/main.go` and the postgres adapter: (1) **`gincommon.InitTracingFromEnv()` was gated on `OTEL_EXPORTER_OTLP_ENDPOINT`**, so in-process spans had no valid trace IDs in local/dev when no collector was configured — siblings always install the TracerProvider (OTLP export is already a no-op until the endpoint is set). Ungated. (2) **`ObservabilityMiddlewares` was only applied inside `NewRouter`**, after the pool was built, so `pgmetrics` never ran and `catalog_admin_*` registration happened after router construction rather than as gincommon's documented metrics-init API. Primed in `main.go` before any collector registration (same `sync.Once` as the later router apply). (3) **No `pgmetrics.InitWithRegisterer` and no `pgCfg.Tracer`**, so pool/query metrics and `db.query` spans were missing from the gincommon pipeline. Added `pgmetrics.InitWithRegisterer` onto `gincommon.MetricsRegisterer()` and `pgadapter.NewOTelTracer` (`internal/adapter/outbound/postgres/otel_tracer.go`) — the same thin adapter both siblings ship, wrapping gincommon's global TracerProvider for `pgcommon.Config.Tracer`. Response `trace_id` still comes only through `gincommon.TraceIDFromContext` (v1.28); the new OTel import is that tracer adapter only. e2e harness and docs (`ARCHITECTURE.md`, `README.md`, `.claude/*`, this §3.3/§11) updated to match. No wire-contract change. |
| 1.30 | 2026-09-09 | **Shared-library Postgres alignment with `iam-org-membership`/`iam-realm-provisioner`** (prompted by "all database connection/configuration/operation pass through pgcommon"). Bumped `platform-pgcommon` **v1.2.1 → v1.3.0** so this service can use `IsConnectionException`/`IsInsufficientResources`/`IsPgError` instead of inspecting `*pgconn.PgError` with `errors.As`. Four code changes, all matching the siblings' postgres adapter: (1) **`wrapConnErr` remaps SQLSTATE class 08/53/57/58 to `domain.ErrDBUnavailable`** via those pgcommon helpers (57/58 have no dedicated helper — classified from the `(SQLSTATE 57…)` / `(SQLSTATE 58…)` text `pgconn` puts in `Error()`), so production HTTP never type-asserts a raw PgError. Non-availability PgErrors still pass through for service-layer `IsUniqueViolation`/`IsCheckViolation` matching. (2) **Inbound `HandleError` dropped its `pgconn` import** — the leaked-PgError 503 fallback now uses the same helpers as wrapConnErr (`isOperatorOrSystemErrorSQLState` duplicated in the HTTP package so inbound never imports the outbound postgres adapter). (3) **`MigrationDSNFromEnv()` takes no `appDSN` argument**, applying `ApplyStatementTimeout` to `MIGRATION_DATABASE_URL` itself and falling back to `DSNFromEnv()` — the previous `(appDSN)` form skipped timeout on the migration URL. (4) **`ApplyStatementTimeout` is a no-op on empty DSN and already-timeout DSNs** (idempotent). Deliberately **not** copied from the siblings: `GUCProvider`/`SystemPoolConfig`/`TxRunner` — this service has no RLS and no multi-statement/outbox write (CAT-FAIL-3, §4.3, §7). §3.1 pin, §3.3 mermaid, §3.3.2, and §19 `db_unavailable` updated. No wire-contract change. |
| 1.31 | 2026-09-09 | **Test harness Postgres connections now go through pgcommon too** (same prompt as v1.30 — the leftover gap). `test/e2e` and `test/postgres` opened a second raw `pgxpool.New` beside the production `pgcommon.Pool` for trigger/assert SQL. Replaced with `test/dbseed` wrapping `pgcommon.NewPool`/`WithConn`, matching `iam-org-membership`/`iam-realm-provisioner`. Production path unchanged. |
| 1.32 | 2026-09-10 | **Structural realignment to match `iam-lld-org-membership-service.md`'s section template — no functional/contract change.** Renumbered and regrouped §12 onward to follow that sibling LLD's outline exactly, continuing the same "renumber the tail, keep §1–§11 stable" convention v1.24 used to align with `iam-lld-user-profile.md`'s template: §12 Configuration (was §13), §13 Deployment and Scaling (was §14), §14 Testing Strategy (was §15), §15 GDPR/Data Lifecycle/Compliance (was §17), §16 Open Questions and Sign-off Register (was §18) — this section now also houses the former standalone **§12 Decision Register** as its own "Decision Register" subsection immediately above Group A, since `iam-lld-org-membership-service.md` has no separate decision-register section of its own and this document's own Group C already treated the two as one register in substance ("that register *is* this document's Group C"); §17 Appendix — Error Taxonomy (was §19 Appendix A — Error Taxonomy, dropping the "A" to match the sibling's naming, since folding the Glossary and Runbooks out from under separate Appendix B/C letters leaves only one appendix); **§18 Integration Details (new)** — this service's integration surface restated from a dependency-table-and-per-consumer-subsection shape matching the sibling's §18, built entirely from facts this document already stated (§2, §5.4, §6, §9.3) rather than any new integration requirement — Core and Group Mapping are documented as callers of CAT-I1/CAT-I2, since this service itself has no outbound edge to describe (§3, §7); **§19 Migration Strategy (renamed from Migration Plan, was §16)** — same content, plus a new §19.5 "Historical runbook procedures (closed)" subsection folding in the former Appendix C §C.1/§C.3 runbooks (the closed `410 Gone` soak-recovery and pre-Contract rollback procedures), which overlapped substantially with this section's own already-stated rollback narrative; **§20 Operational Considerations (new)** — folds in the former Appendix C §C.2 (forcing a consumer cache refresh) and §C.4 (credential rotation) runbooks verbatim in substance, plus two short subsections synthesizing already-stated facts about `/readyz`'s dual-dependency check (§16 CAT-D11) and the optimistic-lock-conflict alert (§11.2/§11.5); **§21 Performance Considerations (new)** — restates the already-stated per-endpoint latency budgets (§5.4, §11.1) and cache-TTL sizing rationale (§6.1) in the sibling's own per-workload-class subsection shape, adding no new figure. The former **§20 Appendix B — Glossary** folds into a new **§1.2 Glossary** subsection of Document Overview (org-membership's own §1 has no glossary, but dropping the terms outright rather than relocating them would have made this document harder to read standalone, the same reasoning that justified keeping a Decision Register at all). A new Section renumbering map (v1.31 → v1.32) is added immediately below, mirroring the existing v1.23 → v1.24 map, to resolve any `§N` citation from a revision-history entry dated v1.0–v1.31 to its current location — per this document's own established convention (v1.24's own entry, above), revision-history entries dated v1.0–v1.31 are **not** retroactively renumbered; only live cross-references in the section bodies below were updated, together with the small number of `Document 1 §N`, `org_membership_lld_5.md §N`, `HLD §N`, and literal quoted code-comment citations (e.g. `"LLD §16 step 4"` in Core's own `main.go`) that were deliberately left untouched because they name a different document's section or a fixed historical string, not this document's own numbering. No code changed — markdown-only, verified by re-reading every renumbered section for a dangling or mismatched `§` citation after the pass. |
| 1.35 | 2026-09-10 | **Merged test coverage closed to 100%** (previously 99.9%, gate is ≥98%). `go tool cover -func` traced the entire remaining gap to a single statement: `postgres.DSNFromEnv`'s no-`DATABASE_URL` branch (the `PG_*`-vars path, which always calls `ApplyStatementTimeout`) had no test exercising it directly — every existing `DSNFromEnv` test set `DATABASE_URL`, hitting only the verbatim-return branch. Added `TestDSNFromEnv_NoDatabaseURL_AppliesStatementTimeout` (`dsn_test.go`), which unsets `DATABASE_URL`, sets `PG_USER`/`PG_DBNAME`/`PG_HOST`/`PG_STATEMENT_TIMEOUT`, and asserts the resulting DSN carries both the host and the appended `statement_timeout` option — a real regression test for the branch, not a coverage-only stub. No production code changed. Verified: `go build`/`go vet ./...` (default/`-tags=e2e`/`-tags=integration`), `gofmt -l .`, `go-arch-lint check`, full `make test-ci` (unit + postgres + e2e), merged coverage **100.0%**. `README.md`/`ARCHITECTURE.md`/`.claude/CLAUDE.md`'s coverage-percentage citations updated to match. |
| 1.34 | 2026-09-10 | **Third-party Go dependencies bumped to latest via `go get -u ./...` + `go mod tidy` — no functional/contract change, one real breaking change caught and fixed.** Direct bumps: `jackc/pgx/v5` v5.10.0 → v5.11.0, `redis/go-redis/v9` v9.8.0 → v9.22.0, `stretchr/testify` v1.11.1 → v1.12.1, `swaggo/swag` v1.8.12 → v1.16.6, `go.opentelemetry.io/otel` (+ `trace`/`metric`/`sdk`/`otlptrace`/`otlptracegrpc`) v1.45.0 → v1.46.0, plus dozens of indirect transitive bumps; both private shared libraries (`platform-gincommon`, `platform-pgcommon`) were already at their latest published tag (v1.3.0) and needed no bump. **Breaking change:** pgx v5.11.0 added `TypeMap() *pgtype.Map` to the `pgx.Rows` interface, breaking two hand-rolled test-only `pgx.Rows` implementations that predate this document's `test/dbseed` package (§3, added at v1.31) — `test/dbseed/pool.go`'s `bufferedRows` (fixed by returning its existing `m *pgtype.Map` field) and `internal/adapter/outbound/postgres/repo_whitebox_test.go`'s `mockRows` (fixed by returning a fresh `pgtype.NewMap()`, since that mock's `Scan` is a fixed sentinel-error stub that never touches the map). Neither production code path implements `pgx.Rows` itself (both repositories consume it via `pgxpool.Pool.Query`), so no production code changed. `docs/swagger/*` regenerated via `make swag` after the swag major-version jump and diffed by hand — all resulting changes confirmed benign (an `additionalProperties.format: int64` precision improvement on `record_versions`, a generated-header comment format tweak, and new library-internal fields on the `swag.Spec` struct literal in `docs.go` — no OpenAPI-surface change). Verified: `go build`/`go vet ./...` (plus `-tags=e2e`/`-tags=integration`), `gofmt -l .`, the full unit suite, `test/postgres` and `test/e2e` (both against real Docker-backed Postgres/Valkey, confirming pgx v5.11.0 and go-redis v9.22.0 work correctly at runtime and not just at compile time), `make vuln-check` (0 new findings), `go mod verify`, and `go-arch-lint`, all green; merged coverage **99.9%**, comfortably above the 98% gate. §1's Version/Date header and every other document's `LLD v1.33` cross-reference (`README.md`, `ARCHITECTURE.md`, `.claude/CLAUDE.md`) updated to `v1.34` in the same pass. |
| 1.33 | 2026-09-10 | **`catalog_admin_request_duration_seconds` converted from a Summary to a Histogram, reversing v1.6's original choice** — see new decision-register entry **CAT-D13** (§16) for the full reasoning. Prompted by a direct comparison against `iam-org-membership`'s `deploy/monitoring/slo-rules.yml` (multi-window multi-burn-rate SLO alerting): a Summary's client-side quantiles cannot compute a per-request good/bad-event ratio or be aggregated across routes with `histogram_quantile()`, both of which a genuine error-budget burn-rate SLO needs — the existing threshold-only `HighLatency`/`CriticalLatency` alerts (§11.5) don't require this, which is why the gap went unnoticed until this comparison. **Code:** `internal/adapter/outbound/metrics/metrics.go`'s `RequestDuration` is now a `*prometheus.HistogramVec` with buckets (`5/10/15/20/30/40/50/75/100/250/500/1000/2500` ms) chosen to land exactly on §11.1's own SLO thresholds; the `Observe()` call site (`router.go`'s `requestMetricsMiddleware`) is unchanged, since `prometheus.Observer` is satisfied by both metric types — a constructor-only change, verified via `go build`/`go vet ./...`/`gofmt -l .`/the full unit suite, all green, with no test needing a behavior change (`TestRegister_PreInitializesKnownLabels`, `TestRequestMetricsMiddleware_*` all pass unmodified). **New:** `deploy/monitoring/slo-rules.yml` — three route-class SLOs (public department reads/CAT-6-7 at 40 ms, internal bulk reads/CAT-I1-I2 at 30 ms, operator routes/CAT-1-2-4-5 at 100 ms, matching §11.1's own grouping exactly, including its choice to give CAT-4 and CAT-5 the same 100 ms target on their shared `/api/v1/operator/plans/:code` route rather than needing a method label to split them) with 5m/1h recording rules and fast/slow multi-window burn-rate alerts, mirroring `iam-org-membership`'s own file's structure but this service's own `critical`/`warning` severity vocabulary (§11.5) rather than that sibling's page/ticket labels. §11.2's metrics bullet and §11.5's alert table updated to match; `deploy/monitoring/dashboards/catalog-admin-requests-writes.json`'s latency panel changed from a single Summary-series query to three `histogram_quantile()` targets (p50/p90/p99). `ARCHITECTURE.md`, `README.md`, and `.claude/operations.md` updated to match — all three previously described this metric as a deliberate Summary; that description is now the change being reversed, not a remaining fact. Found while executing an unrelated `deploy/` parity pass against `iam-org-membership`'s own `deploy/` directory (which surfaced the missing `slo-rules.yml` in the first place) — this entry and CAT-D13 are the only load-bearing (code + contract-adjacent) outcome of that pass; the rest was Helm-chart parity (imagePullSecrets, a writable `/tmp` mount for `readOnlyRootFilesystem: true`, parameterized `podSecurityContext`/`securityContext`, `podAnnotations`/`podLabels`/`nodeSelector`/`tolerations` pass-through, `serviceAccount.name` override) and a stale-citation sweep across every `deploy/` file (many comments still cited pre-v1.24 LLD section numbers, two renumbering passes behind). |


---

## Section renumbering map (v1.23 → v1.24)

Use this table to resolve any `§N` citation from a revision-history entry dated v1.0–v1.23 (above) to where that content now lives. Live cross-references in the sections below this point already use v1.24 numbering.

| v1.23 § | v1.24 § | v1.23 § | v1.24 § |
|---|---|---|---|
| *(unnumbered)* Document Overview | §1 | §11 Failure handling | §9 |
| *(unnumbered)* Relationship to source documents | §1.1 | §11.1 Failure matrix | §9.3 |
| §1 Service Overview | §2 (intro) | §11.2 Failure invariants | §9.4 |
| §2 Responsibilities | §2.1 | §12 Migration plan | §16 |
| §3 Non-goals | §2.2 | §12.1–§12.4 | §16.1–§16.4 |
| §4 Architecture and Package Layout | §3 | §13 Observability | §11 |
| §4.1–§4.3.3 | §3.1–§3.3.3 | §13.1–§13.6 | §11.1–§11.6 |
| §5 Data Model | §4 | §14 New decision register entries | §12 |
| §5.1 `departments` DDL | §4.2 | §15 Configuration | §13 |
| §5.2 `plans` DDL | §4.2 | §16 Deployment and Scaling | §14 |
| §5.3 Ownership boundary | §4.6 | §16.1–§16.4 | §14.1–§14.4 |
| §5.4 Data ownership summary | §4.7 | §17 Testing Strategy | §15 |
| §5.5 ER diagram | §4.8 | §17.1–§17.6 | §15.1–§15.6 |
| §6 Endpoint Catalog (table) | §5.3 | §18 GDPR, Data Lifecycle, and Compliance | §17 |
| §6.1 Key request flows | §8.3 / §8.4 | §18.1–§18.4 | §17.1–§17.4 |
| §7 Internal APIs (§7.1/§7.2) | §5.4, §8.4.8/§8.4.9 | §19 Open Questions and Sign-off Register | §18 |
| §8 Cache architecture | §6 | §20 Appendix A — Error Taxonomy | §19 |
| §9 Security model | §10 | §21 Appendix B — Glossary | §20 |
| §10 Event Architecture | §7 | §22 Appendix C — Operational Runbooks | §21 |
| §10.1–§10.8 | §7.1/§7.3/§7.2/§7.4/§7.4.1/§7.5/§7.6/§7.7 *(reordered — see §7 intro)* | | |

---

## Section renumbering map (v1.31 → v1.32)

Use this table to resolve any `§N` citation from a revision-history entry dated v1.0–v1.31 (above) to where that content now lives. Live cross-references in the sections below this point already use v1.32 numbering. Sections 1–11 are unchanged in number (§1.2 Glossary is new content, not a renumbering); only §12 onward moved, per the v1.24-style realignment recorded in that revision's own entry above.

| v1.31 § | v1.32 § | v1.31 § | v1.32 § |
|---|---|---|---|
| §12 Decision Register | §16 (as the "Decision Register" subsection) | §17 GDPR, Data Lifecycle, and Compliance | §15 |
| §13 Configuration | §12 | §17.1–§17.4 | §15.1–§15.4 |
| §14 Deployment and Scaling | §13 | §18 Open Questions and Sign-off Register | §16 |
| §14.1–§14.4 | §13.1–§13.4 | §19 Appendix A — Error Taxonomy | §17 |
| §15 Testing Strategy | §14 | *(no v1.31 equivalent)* | §18 Integration Details (new) |
| §15.1–§15.6 | §14.1–§14.6 | §16 Migration Plan | §19 Migration Strategy |
| §16.1–§16.4 | §19.1–§19.4 | *(no v1.31 equivalent)* | §20 Operational Considerations (new) |
| §20 Appendix B — Glossary | §1.2 Glossary | §21 Appendix C — Operational Runbooks §C.2/§C.4 | §20.3/§20.5 |
| — | — | §21 Appendix C — Operational Runbooks §C.1/§C.3 | §19.5 (historical, closed) |
| — | — | *(no v1.31 equivalent)* | §21 Performance Considerations (new) |

---

## Table of Contents

1. [Document Overview](#1-document-overview)
2. [Service Responsibilities and Boundaries](#2-service-responsibilities-and-boundaries)
3. [Architecture and Package Layout](#3-architecture-and-package-layout)
4. [Data Model](#4-data-model)
5. [API Contract](#5-api-contract)
6. [Caching Design](#6-caching-design)
7. [Event Architecture](#7-event-architecture)
8. [Key Request Flows](#8-key-request-flows)
9. [Concurrency, Consistency, and Failure Handling](#9-concurrency-consistency-and-failure-handling)
10. [Security](#10-security)
11. [Observability](#11-observability)
12. [Configuration](#12-configuration)
13. [Deployment and Scaling](#13-deployment-and-scaling)
14. [Testing Strategy](#14-testing-strategy)
15. [GDPR, Data Lifecycle, and Compliance](#15-gdpr-data-lifecycle-and-compliance)
16. [Open Questions and Sign-off Register](#16-open-questions-and-sign-off-register)
17. [Appendix — Error Taxonomy](#17-appendix--error-taxonomy)
18. [Integration Details](#18-integration-details)
19. [Migration Strategy](#19-migration-strategy)
20. [Operational Considerations](#20-operational-considerations)
21. [Performance Considerations](#21-performance-considerations)

---
## 1. Document Overview

This document is the low-level design for the **Catalog / Admin Config Service** — the first of three services extracted from **Org & Membership** (O&M) per **ADR-0007** (`adr-0007-extract-catalog-group-mapping-tender-acl.md`), Wave 1 of 3. It refines Document 1's (`01-hld-delta-decomposition.md`) decomposition rationale and the relevant sections of the source-of-truth `org_membership_lld_5.md` into an implementable specification: the exact schema, endpoint contracts, cache design, migration sequencing, and operational characteristics needed to build and run this service independently of O&M.

The Catalog / Admin Config Service owns the platform's two **global, non-tenant-scoped reference catalogs** — `departments` and `plans` — that previously lived inside O&M's own database. It does **not** own the per-tenant override delta (`tenants.feature_flags`, stays in Core/O&M — §2.2, §4.6), pricing/billing, metering, or the I-8 hot-path entitlement merge (§2.2).

Where this document and `org_membership_lld_5.md` disagree on an invariant carried over unchanged from that source LLD, the source LLD is authoritative for the invariant's original rationale; this document's job is to state clearly which invariants transferred unchanged (§4.2) versus which required a substantive new design decision at extraction time (§16's decision register). Where this document and the shipped `iam-catalog-admin` implementation disagree, a code-vs-LLD reconciliation pass corrects the document (see Revision History above; **CAT-D8**, §16, is one such correction) rather than letting the two silently drift apart.

### 1.1 Relationship to source documents

| Source | What it specifies | Where this LLD refines it |
|---|---|---|
| ADR-0007 | The decision to extract `departments`/`plans`/`tender_acl` into three Wave services | §1, §19 |
| Document 1 (`01-hld-delta-decomposition.md`) §2.1 | "Stays in Core" vs. "moves out" table | §2 |
| Document 1 §4.1 | The `tenant_feature_flags` naming note — why the per-tenant override delta stays in Core | §2.2, §4.6, §16 (CAT-D2) |
| Document 1 §11 | Cross-service migration sequencing (Wave 1) | §19 |
| Document 1 §12 | Cross-service risk register | §6, §16 (CAT-D7) |
| `org_membership_lld_5.md` (`departments`/`plans` sections) | Original schema, invariants (D-1–D-11, OP-1–OP-7, PLAN-1–PLAN-6), cache design | §4, §5, §6, §10 |
| `iam-catalog-admin` (shipped implementation) | Ground truth once code exists — divergences tracked in the Revision History and §16 | Throughout, post-v1.1 |

### 1.2 Glossary

Terms specific to this service, plus the source-LLD terms most load-bearing for reading this document standalone:

- **Baseline** (`plans.feature_set` + named entitlement columns) — the per-tier entitlement defaults this service owns, shared by every tenant on a tier; merged at I-8 read time in Core with the per-tenant **override delta** (§4.6, PLAN-6).
- **Override delta** (`tenants.feature_flags`) — Core's own column, the per-tenant exception layered on top of the baseline; this service never reads or writes it (§2.2, §4.6).
- **`planDefaults(plan)`** — the function, owned by Core, that resolves a tenant's plan tier to its baseline entitlements; as of this extraction it reads this service's `plans` row (via `om:plans`) instead of a local `SELECT` or hardcoded map (§5.4, §19 step 2).
- **PATCH-only** — the write contract for `plans`: no API create or delete of a tier row, since the tier set is fixed to the `tenant_plan` ENUM (PLAN-4). Introducing a new tier is an ENUM migration plus a seed row, never a plain API call.
- **Retirement** — setting `departments.is_active = false`; the only lifecycle-ending state for a department, as distinct from deletion, which is hard-blocked for every department, system or custom (D-4, CAT-3).
- **System department** — a department with `is_system = true` (Engineering, Design, Procurement, Finance, Legal, Tender / BD, Contracts, Planning, HSE, QA / QC at seed time — 10 total); its `code` and `name` are immutable, and it cannot be retired without an operator migration first clearing `is_system` (D-7, D-11).
- **`platform_operator`** — the Keycloak role gating every write endpoint in this service (CAT-1, CAT-2, CAT-5); enforced at the service layer via `rc.Roles`, not a DB mechanism (§10).
- **Mesh-internal** — a route reachable only within the service mesh, mTLS-authenticated, with no external ingress and no JWT parsing (CAT-I1, CAT-I2, §10). This is an authorization/network property (the `iam-system` role check plus NetworkPolicy), **not** a distinct URL namespace — CAT-I1/CAT-I2 are served under the same `/api/v1` prefix as every public and operator route (CAT-D8, §16).
- **`om:departments` / `om:plans` / `gm:departments`** — the consumer-side caches Core and Group Mapping Service maintain of this service's catalogs, populated via CAT-I1/CAT-I2 on a miss (§6). `om:departments` and `gm:departments` are new as of this extraction; `om:plans` already existed in the source LLD under a different data source.
- **Stale-if-error** — the 24-hour-TTL fallback cache key each consumer maintains, served only when the primary key has expired **and** a live call to this service fails (§6, CAT-D4).
- **TTL self-heal** — this document's (and the source LLD's) standing cache-correctness posture: a missed invalidation is bounded by the key's own TTL and corrects itself on next expiry, rather than requiring an active push to be correct (§6, CACHE-3).
- **`record_version`** — the optimistic-locking column on both tables; a CAT-2/CAT-5 write must supply the current value or receive `409 optimistic_lock_conflict` (§5, §9.1, §17).
- **`pending_audit_entries`** — the durable, same-transaction hand-off buffer between a CAT-1/CAT-2/CAT-5 commit and Audit Log's AL-5 ingest; rows are deleted on delivery, so it is not an audit store (§4.2, §7.6.1, CAT-D14).
- **Platform-scope tenant sentinel** — the `tenant_id` Audit Log assigned to platform-owned (non-tenant) entries such as this service's; platform-audit's `audit.PlatformTenantID`, written at enqueue (§7.6.1; `AUDIT_PLATFORM_TENANT_ID` removed in v1.58).
- **Document 1 / Document 2** — this project's own shorthand: Document 1 is `01-hld-delta-decomposition.md` (the ADR-0007 decomposition rationale and cross-service migration sequencing); Document 2 is this document.

---

## 2. Service Responsibilities and Boundaries

The Catalog / Admin Config Service is the authoritative system of record for the platform's two **global, non-tenant-scoped** reference catalogs: the department catalog and the plan entitlement catalog. It is a small, read-heavy, write-rare service — writes happen only on operator action (a new department onboarded for a customer request, a plan tier's entitlements revised), while reads happen continuously as every tenant's authorization/entitlement resolution ultimately depends on this data.

It is the first of three services extracted from Org & Membership (O&M) per ADR-0007, and the lowest-risk cut: neither `departments` nor `plans` carries a `tenant_id` column, neither is RLS-protected, and neither participates in I-8's SQL join. This service introduces **no** new tenant-isolation surface and **no** exposure to the platform's tightest SLO. It is a leaf **on the request path**: no request it serves waits on another IAM service. Its one outbound call, to Audit Log's AL-5, is made only by a background drainer (§7.6.1, §18).

### 2.1 In scope

The service owns and is the sole writer for:

- System of record for the **global department catalog** (`departments`): the operator-managed list of departments a tenant may activate (Engineering, Design, Procurement, Finance, Legal, Tender / BD, Contracts, Planning, HSE, QA / QC, plus operator-added entries).
- System of record for the **plan entitlement catalog** (`plans`): the per-tier baseline entitlements (workflow template limits, tender limits, SSO availability, branding level, trial duration, and the long-tail `feature_set` flags) that every tenant's effective feature set is computed against.
- Serving the previously-undocumented global, tenant-facing reads `GET /api/v1/departments` and `GET /api/v1/departments/:id` (ADR-0007 Action Item 1 — these existed in prose but had no catalogue ID; they receive one here: **CAT-6**, **CAT-7**).
- Serving bulk internal reads so Core Org & Membership and the Group Mapping Service can populate their own local caches (`om:departments`, `om:plans`, `gm:departments`) without either of them holding a live DB connection to this service's database.
- Enforcing every department/plan lifecycle rule that lived in O&M's LLD unchanged: system-department immutability, no hard delete (ever), retirement via `is_active=false` only, plan catalog PATCH-only (no create/delete of tiers).
- Producing the audit record of every CAT-1/CAT-2/CAT-5 write and delivering it durably to the Audit Log Service's AL-5 direct-write ingest (v1.40, **CAT-D14**, §7.6.1): enqueued into `pending_audit_entries` in the write's own transaction, delivered by platform-audit's `auditoutbox.Runner` in the pod (v1.58). Audit Log, not this service, stores, retains and serves the entries.
- Owning the per-tier audit-log query window (`plans.audit_query_window_days`, v1.41, **CAT-D15**), served to the Audit Log Service through CAT-I2.

**What this service explicitly does *not* own** (see §2.2 and Document 1 §4.1): the per-tenant feature-flag override delta (`tenants.feature_flags`), which remains a column on Core's own `tenants` row, written by O-4, which stays in Core.

### 2.2 Out of scope (owned elsewhere)

| Concern | Owner | Why not here |
|---|---|---|
| Per-tenant feature-flag override delta (`tenants.feature_flags`) | Core Org & Membership | This service supplies only the *baseline* (`plans.feature_set` + the named entitlement columns); Core merges its own override delta at I-8 read time (§2.3, §4.6). This service has no concept of "tenant" at all — no `tenant_id` anywhere in its schema. |
| Pricing / billing | Billing Service | `plans` holds what a tier *grants*; what a tier *costs* is Billing's, per the same boundary the HLD already draws (HLD §7.3/§10.7). This service exposes no price, discount, or invoicing data. |
| Metering | Usage & Metering Service | Workflow-template and concurrent-tender limits are entitlement *ceilings*; consumption counters against those ceilings (and all LLM-token/API-request metering) belong to Metering, never here. |
| I-8 hot-path entitlement resolution | AuthZ Enrichment (via Core) | This service has no caller relationship with AuthZ Enrichment at all — direct or indirect. |
| Tenant-facing department/plan *management* | Core Org & Membership | Tenants read (`GET /api/v1/departments`); `GET /api/v1/tenants/:id/departments` stays in Core (§10). Only `platform_operator` writes here. |
| Audit-trail storage, retention, tenant/operator querying, and enforcement of the per-plan query window | Audit Log Service | This service only *produces* entries (AL-5, §7.6.1) and *supplies* the window values (CAT-I2, CAT-D15). `pending_audit_entries` is a delivery buffer, emptied on delivery — not the local audit store CAT-D10 rejected. |
| New entitlement dimensions independent of the HLD's feature matrix | HLD's plan-feature matrix (§6.6) | New named columns are added only when that matrix grows; everything else goes in `feature_set` — this service does not grow its own entitlement vocabulary unilaterally. |

### 2.3 The baseline vs. override split (design note)

`plans.feature_set` is the **baseline** — shared by every tenant on a tier. `tenants.feature_flags` (Core's column) is the **per-tenant override delta**. This service never reads or writes `tenants.feature_flags`, has no visibility into any tenant's override state, and computes no "effective" value itself — that merge happens exclusively in Core, at I-8 read time, per PLAN-6's unchanged rule:

```
effective_features(tenant) = planDefaults(tenants.plan) ⊕ tenants.feature_flags
                              └─ this service's plans row ─┘   └─ Core's own column ─┘
```

`⊕` is the same flat, per-key, override-wins, scalar-only merge as before (PLAN-6(d)) — nested values are still rejected, still at write time (this service rejects a non-scalar `feature_set` value the same way Core rejects a non-scalar `feature_flags` override). **This service owns the left operand only.** Document 1 §4.1 records why the ADR's "`tenant_feature_flags`" shorthand does not imply a third table belongs here. §4.6 restates this boundary against the full data-ownership table; §16 (CAT-D2) records the decision not to relocate the override delta here.

---

## 3. Architecture and Package Layout

**Stack:** Go · Gin · pgx/v5 — identical technology baseline to every other IAM service (HLD §3.3), so the same `platform-gincommon`/`platform-pgcommon` shared libraries apply unchanged. `platform-events` is a dependency for its SNS `Publisher` only (§3.3.3) — this service publishes one lightweight advisory SNS notification (`DepartmentCatalogChanged`, §7.2) through `events.NewSNSPublisher`, with no transactional outbox and no SQS consumer. Since v1.40 it also makes one outbound HTTP call, to Audit Log's AL-5, from background delivery only — since v1.58 through the shared `platform-audit` library's outbox `Runner` and client (§7.6.1).

**Package layout** mirrors O&M's own layering (handler → service → repository), scaled down to reflect the much smaller domain: two catalog aggregates (`Department`, `Plan`) plus the audit-enqueue path (`AuditEntry`, handed to `platform-audit`'s `auditoutbox.Enqueuer`, §7.6.1), no RLS layer, no tenant-context GUC bridge (there is no tenant context to bridge — this is the one IAM service in the whole stack that genuinely has none), and no event outbox (§7). There is a single composition root (`cmd/catalog-admin-config/main.go`) — unlike `iam-user-profile`'s two (`cmd/server`, plus a `cmd/reconciler` CronJob for signature erasure). The one background task, `platform-audit`'s AL-5 delivery `Runner` (wired by `newAuditOutbox` in `cmd/catalog-admin-config/audit_delivery.go`), is a goroutine inside the same server process, started by `main.go` and stopped by `runner.Stop` after the API drain on shutdown, not a second binary or CronJob (§13). The same binary's `audit-admin` subcommand (`auditadmin.go`) is an operator tool for parked audit rows; it never starts the service.

```
iam-catalog-admin/
├── cmd/
│   └── catalog-admin-config/
│       ├── main.go                        # composition root — wires pool + cache + repos + services + handlers;
│       │                                  #   no GUCProvider (no RLS/tenant GUC, §10), no outbox/SQS drain
│       │                                  #   step in shutdown (§7); validateRequiredEnv (§12)
│       ├── main_test.go                   # TestValidatePostgresConfig_*, TestValidateRequiredEnv_*
│       ├── main_codec_test.go             # buildEventCodec against a fake Glue endpoint, envOr, pingerFunc
│       ├── main_metrics_test.go           # TestMain: production metrics identity + Register (§11.2)
│       ├── audit_delivery.go              # newAuditOutbox: platform-audit Enqueuer + Runner from the AUDIT_* env,
│       │                                  #   auditStopTimeoutFor (§7.6.1, v1.58)
│       ├── auditadmin.go                  # `catalog-admin-config audit-admin`: parked-row operator tool
│       ├── audit_delivery_test.go
│       └── swagger_info.go                # swaggo @title/@version metadata
├── api/
│   ├── asyncapi.yaml                      # DepartmentCatalogChanged contract (§7.4)
│   └── embed.go                           # embeds it; served at GET /asyncapi.yaml and GET /asyncapi
├── internal/
│   ├── core/
│   │   ├── domain/                        # entities, value objects, domain errors — no internal imports at all
│   │   │   ├── department.go              # Department (§4.2); ValidateDepartmentCode, NormalizeDisplayName (§5.4)
│   │   │   ├── plan.go                    # TenantPlan/BrandingLevel enums, Plan, PlanPatch (§4.1, §4.2)
│   │   │   ├── audit.go                   # AuditEntry, AuditRequest, AuditKey, the Department*/PlanUpdatedAudit/
│   │   │   │                              #   TrialProfileUpdatedAudit builders, capMetadata (8 KiB) (§7.6.1)
│   │   │   └── errors.go                  # sentinel errors, DomainError, NewError, WithDetails (§17)
│   │   ├── port/                          # interfaces required by the core
│   │   │   ├── department_repository.go
│   │   │   ├── plan_repository.go
│   │   │   ├── cache.go                   # Cache — advisory-only (CAT-FAIL-1, §9.4); nil is a valid config
│   │   │   ├── event_notifier.go          # EventNotifier, DepartmentChangeType (§7.2)
│   │   │   ├── audit.go                   # WithAuditRequest/AuditRequestFromContext (§7.6.1)
│   │   │   └── logger.go                  # Logger — service-layer WARN logging
│   │   └── service/                       # use cases
│   │       ├── department_service.go      # CAT-1/2/3/6/7 + CAT-I1's listing half; cat:departments cache
│   │       ├── plan_service.go            # CAT-4/5 + CAT-I2's listing half; cat:plans cache
│   │       ├── cache_invalidation.go      # invalidateCatalogKey — delayed double delete of cat:* (§6.1)
│   └── adapter/
│       ├── inbound/
│       │   └── http/                      # Gin handlers, DTOs, router, middleware
│       │       ├── department_handler.go  # CAT-1/2/3/6/7
│       │       ├── plan_handler.go        # CAT-4/5
│       │       ├── internal_handler.go    # CAT-I1/I2 — mesh-only bulk reads; same package as every other
│       │       │                          #   route, not a separate `internalapi` package (corrected v1.23)
│       │       ├── asyncapi_handler.go    # GET /asyncapi — HTML event-catalog viewer
│       │       ├── router.go              # single source of truth for routes/middleware (§8.4.0)
│       │       ├── middleware.go          # IdentityBridgeMiddleware (also attaches the audit caller via
│       │       │                          #   port.WithAuditRequest, §7.6.1), RequireOperatorRole, RequireSystemRole
│       │       │                          #   (operator gates refuse the iam-system identity, §10.3),
│       │       │                          #   RequireJSONContentType, NormalizeAuthErrors, HandleError,
│       │       │                          #   leaveToRequestContext (request deadline → gincommon's 503) (§10, §17)
│       │       ├── dto.go                 # ErrorResponse, request/response DTOs
│       │       ├── errors.go              # newErrorResponse
│       │       ├── swagger_initializer.go # /swagger/*any handler + swaggo entrypoint
│       │       └── swagger_theme.go       # custom Swagger UI CSS
│       └── outbound/
│           ├── events/                    # EventNotifier implementations (§7.2)
│           │   ├── noop_notifier.go       # NoopEventNotifier — default when CATALOG_SNS_TOPIC_ARN unset; zero deps
│           │   ├── sns_notifier.go        # SNSEventNotifier — publishes DepartmentCatalogChanged to
│           │                              #   iam-catalog-events SNS; wired by main.go when CATALOG_SNS_TOPIC_ARN set
│           │   ├── glue_codec.go          # GlueCodec — Glue wire header; version resolved by definition at startup (§7.4.1)
│           │   ├── validating_codec.go    # ValidatingCodec — payload checked against the embedded schema before publish
│           │   ├── schemas.go             # //go:embed schemas/*.json; ProducedSchemas()
│           │   └── schemas/department_catalog_changed.json  # schema-gov extract output (CI drift-gated)
│           ├── postgres/                  # repository impls + migrations/
│           │   ├── department_repository.go  # Insert/Update: FOR UPDATE pre-image (Update) + write + audit
│           │   ├── plan_repository.go        #   enqueue, one transaction (§7.6.1, §9.2)
│           │   ├── audit_outbox.go        # enqueueAudit → platform-audit auditoutbox.Enqueuer;
│           │   │                          #   AuditEnqueueConfig (IDFromKey, key = domain.AuditKey) (§7.6.1)
│           │   ├── db.go                  # MigrationDSNFromEnv, withPool, wrapConnErr
│           │   ├── logger.go              # NewDomainLogger — bridges pgcommon's slow-query logger
│           │   ├── migrate.go             # MigrateSchema = RunMigrations (embed.FS, bypasses PgBouncer) +
│           │   │                          #   AdoptAuditOutbox (AdoptAsBuilt, ApplySchema) (§4.4)
│           │   └── migrations/            # 000001_init_schema (consolidated: schema, audit outbox,
│           │                              #   trial profiles, triggers, grants, seed) (§4.4)
│           ├── valkey/                    # cache impl (go-redis/v9 directly — no platform-* dependency)
│           │   └── cache.go               # DepartmentsKey/PlansKey constants, hit/miss metrics (§6)
│           └── metrics/                   # iam_catalog_admin_* business metrics
│               ├── metrics.go             #   (§11.2) built with gincommon's Tier 3 constructors; nil-safe
│               │                          #   recording helpers (cross-cutting — used by the inbound HTTP
│               │                          #   adapter, the outbound postgres/valkey adapters)
│               └── standard_test.go       # production registration order + the scrape metricslint checks
├── pkg/
│   └── requestctx/
│       └── context.go                     # RequestContext{UserID, TenantID, Roles, ClientIP, UserAgent},
│                                          #   HasRole, IsOperator(), IsSystem()
├── docs/
│   ├── swagger/                           # OpenAPI 3 spec — GENERATED by `make swag` (swaggo), checked in;
│   │                                      #   CI `make swag-check` fails the build on any drift
│   ├── architecture/                      # README.md + mermaid/ (layer-model, write-flow, cache-strategy)
│   ├── observability/                     # Observability Standard: README (identity, tiers, CI, SLOs),
│   │                                      #   metric-registry.md (generated, CI drift-checked), migration.md
│   │                                      #   (renamed metrics), runbooks.md (one entry per alert) (§11)
│   └── lld/iam-lld-catalog-admin-config-service.md   # this document
├── deploy/
│   ├── helm/                              # Chart.yaml, values.yaml, templates/ (2 replicas, no reconciler
│   │                                      #   CronJob — unlike iam-user-profile's signature-erasure one)
│   ├── messaging/                         # SNS/SQS infrastructure (§7.2)
│   │   ├── README.md                      # architecture diagram + status table
│   │   └── sns_infrastructure.tf.example  # Terraform: iam-catalog-events SNS + catalog-orgm-q /
│   │                                      #   catalog-groupmap-q SQS queues + DLQs + filter policies
│   └── monitoring/                        # app-alerts.yml, slo-rules.yml, schema-registry-alerts.yml +
│                                          #   dashboards/ (one Grafana board, no audit panels — §11.4)
├── test/                                  # unit/ (mocks, no Docker), postgres/ (testcontainers, -tags=integration),
│                                          #   e2e/ (full-stack HTTP, -tags=e2e), fixtures/, dbseed/ (pgcommon-backed
│                                          #   seed SQL), integration/ (floci Glue + SNS + SQS, -tags=integration,
│                                          #   §7.4.1) — audit delivery is covered in unit/, postgres/, e2e/ (§14)
├── scripts/                               # init-floci.sh, merge_coverage.py, patch-swagger-extensions.py,
│                                          #   validate_metrics.py — local dev/CI tooling only
├── .github/                               # workflows/ (ci, validate-test, validate-quality, changelog-check, release,
│                                          #   schema-registry, schema-prune, freeze-watchdog, schema-health-quarterly)
│                                          #   + scripts/ (arch-lint, check-swagger-stale, coverage-gate,
│                                          #   metricslint.sh + metrics-inventory.py (`make metrics-lint` /
│                                          #   `metrics-inventory`), check-alert-runbooks.py, …)
├── ARCHITECTURE.md  CACHE_DESIGN.md  CHANGELOG.md  README.md
└── Dockerfile  docker-compose.yml  Makefile  go.mod  go.sum  .go-arch-lint.yml
```

### 3.1 Shared library dependencies (HLD §15.4)

```
require (
    github.com/BCBP-SOLUTIONS-FZC-LLC/platform-audit                  v0.1.1
    github.com/BCBP-SOLUTIONS-FZC-LLC/platform-events/v2              v2.3.0
    github.com/BCBP-SOLUTIONS-FZC-LLC/platform-gincommon/v2           v2.6.0
    github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2            v2.0.2
    github.com/aws/aws-sdk-go-v2                                   v1.48.0
    github.com/aws/aws-sdk-go-v2/config                            v1.33.18
    github.com/aws/aws-sdk-go-v2/service/glue                      v1.171.0
    github.com/aws/aws-sdk-go-v2/service/sns                       v1.48.0
    github.com/santhosh-tekuri/jsonschema/v6                       v6.0.3
)
```

`platform-audit` v0.1.1 (v1.58) owns AL-5 delivery: `auditoutbox` (the `Enqueuer` the repositories call in the write's transaction, the delivery `Runner`, `AdoptAsBuilt`/`ApplySchema`, `CheckEnqueueAccess` and the parked-row helpers behind `audit-admin`), `config.FromLookup` for every `AUDIT_*` variable, and its own AL-5 client, which owns the transport (§7.6.1). The service no longer has an AL-5 client of its own, so `go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp` — direct from v1.40 to v1.57 — is back to an **indirect** dependency.

`platform-events/v2` v2.3.0 is a direct dependency for its SNS `Publisher` only (`events.NewSNSPublisher` + `events.WithCodec`/`WithAttributes`, `config.LoadSNS()`) — its outbox and SQS-consumer halves are unused (§3.3.3). `iam-keycloakclient` is **not** a dependency. The AWS SDK v2 SNS packages are a direct dependency (added v1.36) for the `SNSEventNotifier` (§7.2); `service/sqs` is used only by `test/integration`. Since v1.37 so are `aws-sdk-go-v2/service/glue`, for the one startup `GetSchemaByDefinition` lookup that Glue-frames `DepartmentCatalogChanged` (§7.4.1), and `santhosh-tekuri/jsonschema/v6`, for validation before publish. Gin middleware, logging, tracing, and the `/healthz` handler come from `platform-gincommon`; env-driven config resolution (`ConfigFromEnv`), the pgx pool, migrations, and structured pg-error matching (`IsUniqueViolation`/`IsCheckViolation`/`ConstraintName`/`IsConnectionException`/`IsInsufficientResources`/`IsPgError`) from `platform-pgcommon`, used **without** the `GUCProvider` option (§3.3.2) since there is no RLS/tenant-context GUC to inject for either `departments` or `plans` (§4.3, §10).

### 3.2 Dependency rules (enforced in CI)

- `core/domain` imports nothing outside itself (no adapter, no framework, no infrastructure).
- `core/port` imports only `core/domain`.
- `core/service` imports only `core/domain` and `core/port`.
- `adapter/*` implements `core/port` and uses `core/domain` types; nothing in `core/` imports `adapter/`.
- Outbound adapters (`postgres`, `valkey`, `events`; v1.40's `auditlog` was removed at v1.58, its job now `platform-audit`'s) may depend on `port`, `domain` and `observability` only; in particular the postgres adapter may **not** import `pkg/requestctx`, which is why the audit caller identity reaches it as a `domain.AuditRequest` through `port.WithAuditRequest`/`AuditRequestFromContext` rather than as a `requestctx.RequestContext` (§7.6.1).
- **Enforced by a `go-arch-lint.yml` CI gate** (`.go-arch-lint.yml`, `.github/scripts/arch-lint.sh`, wired into `validate-test.yml`'s `test` job), matching `iam-org-membership`'s own gate — this was previously enforced by code review only (added at v1.17, see revision history). The ten components (`domain`, `port`, `service`, `requestctx`, `observability`, `adapters_inbound`, `adapters_outbound`, `docs_swagger`, `api_embed`, `cmd`) and their allowed dependencies encode exactly the rules above; a PR that violates any of them fails CI before merge, not just at review time.

### 3.3 Shared library integration scope

This section specifies exactly how the three platform libraries are integrated — which exported packages are used, where they are wired, and what is explicitly out of scope. The diagram also shows the one non-platform outbound edge, the AL-5 client (§7.6.1). All three libraries are private Go modules under `github.com/BCBP-SOLUTIONS-FZC-LLC/`, consumed via the versions pinned in §3.1.

```mermaid
flowchart LR
    subgraph svc["iam-catalog-admin"]
        MAIN["cmd/catalog-admin-config/main.go<br/>composition root"]
        HTTP["adapter/inbound/http<br/>Gin handlers"]
        PG["adapter/outbound/postgres<br/>repositories"]
        METRICS["adapter/outbound/metrics<br/>iam_catalog_admin_* business metrics"]
        VK["adapter/outbound/valkey<br/>cache (go-redis/v9 directly)"]
        EVT["adapter/outbound/events<br/>SNSEventNotifier / NoopEventNotifier"]
        DRAIN["cmd/.../audit_delivery.go<br/>platform-audit Runner wiring"]
        AUD["platform-audit<br/>auditoutbox.Runner + audit.Client (AL-5)"]
    end

    GIN["platform-gincommon"]
    PGC["platform-pgcommon"]
    SNS["AWS SNS<br/>iam-catalog-events"]
    AL["Audit Log Service<br/>AL-5 POST /api/v1/internal/audit-entries"]

    MAIN -->|Logger, ObservabilityMiddlewares,<br/>ProtectedMiddlewares,<br/>InitTracingWithConfig, NewSpanTracer,<br/>MetricsHandler, Shutdown| GIN
    HTTP -->|RequestContext, NormalizeAuthErrors,<br/>HealthHandler| GIN
    HTTP -->|IsConnectionException,<br/>IsInsufficientResources, IsPgError| PGC
    METRICS -->|MetricsRegisterer,<br/>MetricsConstLabels| GIN
    MAIN -->|ConfigFromEnv,<br/>NewPool, migrate.Runner,<br/>pgmetrics.InitWithIdentity| PGC
    MAIN -->|"domain.Logger<br/>(Config.Logger, migrate.Runner.Logger)"| PGC
    MAIN -->|"Config.Tracer<br/>(gincommon.NewSpanTracer)"| PGC
    PG -->|RunInTx, IsUniqueViolation,<br/>IsCheckViolation, ConstraintName,<br/>IsConnectionException,<br/>IsInsufficientResources, IsPgError| PGC
    MAIN -->|"wires SNSEventNotifier<br/>when CATALOG_SNS_TOPIC_ARN set"| EVT
    EVT -->|"sns.Publish (DepartmentCatalogChanged)<br/>aws-sdk-go-v2/service/sns"| SNS
    MAIN -->|"newAuditOutbox<br/>(delivers when AUDIT_LOG_BASE_URL set)"| DRAIN
    PG -->|"Enqueuer.Enqueue<br/>(in the write's transaction)"| AUD
    DRAIN --> AUD
    AUD -->|"POST AL-5 (background only,<br/>never on a request path)"| AL
```

#### 3.3.1 `platform-gincommon` — HTTP middleware, logging, tracing

This service is a **Gin HTTP service only**, with no gRPC surface. `gincommon.ObservabilityMiddlewares` provides panic recovery, request-ID, tracing, correlation headers, metrics, and structured logging; `gincommon.ProtectedMiddlewares` validates the gateway-injected `x-user-id`/`x-tenant-id` headers are present and well-formed — **no JWT parsing happens in this service or the shared library**, cryptographic verification is the gateway's job upstream. `gincommon.RequestContext(c)` is read by this service's own `IdentityBridgeMiddleware` (§10), which does only the identity-parsing half of O&M's `GUCBridgeMiddleware` — there is no RLS GUC to bridge. `NormalizeAuthErrors` rewrites bare 401 bodies from the shared auth middleware into this service's standard error envelope (§17), ported unchanged from `iam-org-membership`. `/healthz` is registered as `gincommon.HealthHandler()` directly (`internal/adapter/inbound/http/router.go`'s `registerInfraRoutes`) — not a local reimplementation of its `{"status":"ok"}` body; only `/readyz` (which checks Postgres + Valkey) has service-specific logic. As of `v1.3.0`, this service's own business metrics (`internal/adapter/outbound/metrics.Register`, §11.2 — `iam_catalog_admin_*` names; the pre-standard `catalog_admin_*` twins were removed) are built with gincommon's Tier 3 constructors (`NewCounterVec`/`NewGaugeVec`/`NewGauge`/`NewHistogramVec`, v1.54) on `gincommon.MetricsRegisterer()` — the same registerer and `{domain, service, environment}` const labels gincommon's own `platform_http_requests_total`/etc. carry (`gincommon.Config.Domain = "iam"`) — which reject a name, suffix or label outside the standard at startup. The collectors are nil until `Register` (a no-op until `ObservabilityMiddlewares` has set the identity) and call sites record through nil-safe helpers. `Register` is idempotent (first successful call wins), needed because the e2e test suite constructs a fresh composition root per test in the same process. `/metrics` is served by `gincommon.MetricsHandler()` on `METRICS_PORT`. `cmd/catalog-admin-config/main.go` primes `ObservabilityMiddlewares` **before** any collector registration (matching `iam-org-membership`/`iam-realm-provisioner`); `NewRouter` re-applies the same slice onto the Gin engine (gincommon's metrics init is first-call-wins). `gincommon.InitTracingWithConfig` (same identity as the metrics) is called unconditionally so in-process spans get valid trace IDs; an unset `OTEL_EXPORTER_OTLP_ENDPOINT` means `localhost:4317` (Helm points it at the collector), and `OTEL_TRACES_EXPORTER=none` turns export off. The 30 s request deadline is `GinConfig.RequestTimeout` (`DefaultRequestTimeout`), so gincommon runs `TimeoutMiddleware` innermost in `ObservabilityMiddlewares` and metrics, the access log and the span record the same 503 the client gets (v1.54; it was an outer `r.Use`, which recorded 200).

#### 3.3.2 `platform-pgcommon` — config, pool, transactions, error helpers

Used **without** the `GUCProvider` option — the one deliberate difference from every RLS-scoped sibling service (§10). `pgcommon.ConfigFromEnv()` (`cmd/catalog-admin-config/main.go`) resolves `PG_*`/`DATABASE_URL` env vars into a `pgcommon.Config`, returning `[]ConfigWarning` for anything defaulted or questionable instead of silently discarding a parse error — this replaced a hand-rolled env-parsing block that had exactly that bug (`strconv.Atoi` on `PG_MAX_CONNS` with its error discarded, silently defaulting to 0 on a malformed value). Warnings are logged unconditionally; `validatePostgresConfig` then escalates specific insecure-config warnings (`PG_SSLMODE`/`DATABASE_URL`) to a startup panic, but **only** in `production`/`staging`, preserving this service's existing fail-fast posture. The app DSN is `pgcommon.ConfigFromEnv`'s own (`DATABASE_URL` verbatim, else assembled from `PG_*`), and `MigrationDSNFromEnv` (`internal/adapter/outbound/postgres/db.go`) is `pgcommon.MigrationDSNFromEnv()`: `MIGRATION_DATABASE_URL` verbatim, else the app DSN. `PG_STATEMENT_TIMEOUT`/`PG_LOCK_TIMEOUT` are carried as `Config.StatementTimeout`/`LockTimeout` and applied by pgcommon with `SET LOCAL` on every transaction (PgBouncer-safe), never put in a DSN, so migrations are not capped by them; a statement (57014) or lock (55P03) timeout is remapped to `503 db_unavailable`. (v1.54 removed this service's own `DSNFromEnv`/`ApplyStatementTimeout`, added v1.28/v1.30, which appended a `statement_timeout` startup option on top of pgcommon's and also to the migration DSN — matching `iam-org-membership`.) `pgcommon.NewPool` provides pooling, slow-query logging, and OTel query tracing, all of which are RLS-independent and used unchanged. `pgCfg.Tracer` is `gincommon.NewSpanTracer` (v1.54; previously the hand-rolled `pgadapter.NewOTelTracer`, v1.29) — gincommon's own `StartSpan` hook onto its TracerProvider, so every query emits a `db.query` span on the same OTLP pipeline as HTTP spans, matching `iam-org-membership`/`iam-realm-provisioner`. `pgmetrics.InitWithIdentity` shares `gincommon.MetricsRegisterer()` so a single `/metrics` scrape serves HTTP + `iam_catalog_admin_*`/`catalog_admin_*` + `pgcommon_*` collectors together. `pgcommon.RunInTx` wraps every repository call in its own transaction (`withPool` in `db.go`) — there is no `TxRunner` seam here, because every write changes one business row in one table. Since v1.40 (CAT-D14) that transaction is multi-statement for CAT-1/CAT-2/CAT-5: an update path first row-locks its pre-image (`SELECT … FOR UPDATE`), then runs the write, then inserts the `pending_audit_entries` row (`enqueueAuditFromTx`), all inside the same repository call (CAT-FAIL-3, §9.2, §9.4). Reads remain single-statement. Repository and service code matches Postgres errors structurally via `pgcommon.IsUniqueViolation`/`IsCheckViolation`/`ConstraintName` (`department_repository.go`'s `Insert`, `department_service.go`'s `Patch`) rather than a hand-rolled `pgconn.PgError` type-switch or message substring search — this replaced a local `isCheckViolation`/`contains`/`indexOf` helper set that duplicated exactly what `pgcommon` already exposes. As of `v1.3.0` (this service's v1.30), `wrapConnErr` additionally remaps SQLSTATE class `08`/`53` via `IsConnectionException`/`IsInsufficientResources` and class `57`/`58` via the `(SQLSTATE 57…)`/`(SQLSTATE 58…)` text in `Error()` (`isOperatorOrSystemErrorSQLState`) to `domain.ErrDBUnavailable`; other PgErrors pass through `IsPgError` so the service layer can still classify them. Inbound `HandleError` uses the same three helpers as a leaked-PgError fallback and **does not import `pgconn`** — matching `iam-org-membership`/`iam-realm-provisioner`. `migrate.Runner` applies `internal/adapter/outbound/postgres/migrations/*.sql` on startup; the migration DSN must bypass PgBouncer (session-scoped advisory lock) whenever `PG_BOUNCER_MODE=true` (§12). As of `v1.2.0`, `pgcommon.Config.Logger` and `migrate.Runner.Logger` are typed against a public `pkg/domain.Logger` interface (previously the unexported `port.Logger`, structurally impossible to implement from outside the module) — wired via `internal/adapter/outbound/postgres.NewDomainLogger`, a small adapter wrapping this service's own structured logger. Set on both `pgCfg.Logger` (`cmd/catalog-admin-config/main.go`, before `NewPool`) and `RunMigrations`'s logger parameter, so the slow-query tracer's WARN-level logs and each applied migration step now flow through the same structured logger as everything else, rather than being silently dropped (both fields are optional and no-op when nil, which is what every test call site passes).

#### 3.3.3 `platform-events` — publisher only

**Only the SNS `Publisher` is used.** `SNSEventNotifier` (`internal/adapter/outbound/events/sns_notifier.go`) builds its publisher with `events.NewSNSPublisher` over `config.LoadSNS()`, with `events.WithCodec(ValidatingCodec(GlueCodec))` (§7.4.1) and `events.WithAttributes` for the `EventType` MessageAttribute, to publish the one event this service produces (`DepartmentCatalogChanged`, §7.2). The rest of `platform-events` is deliberately unused: no outbox table, no outbox-runner goroutine, no SQS consumer, no `processed_events` dedup ledger. The advisory cache-invalidation hint this event carries does not require at-least-once delivery; a missed publish self-heals within the `cat:departments` 60s TTL, so there is nothing for the outbox machinery to do here. The one durable-delivery path this service does have, `pending_audit_entries` → AL-5 (§7.6.1), is this service's own table, enqueued by its repositories (`internal/adapter/outbound/postgres`) and delivered over HTTP by `platform-audit`'s outbox Runner (`cmd/catalog-admin-config/audit_delivery.go`, since v1.58), not a `platform-events` outbox: an AL-5 entry is a direct write, not a bus event.

---

## 4. Data Model

### 4.1 Extensions and enums

No Postgres extensions are required beyond `pgcrypto`'s `gen_random_uuid()` (or the native `gen_random_uuid()` available on the platform's RDS Postgres version), used for `departments.id`. Two ENUM types are defined in this service's own schema — both moved here from Core at extraction time, since a Postgres ENUM type cannot be shared across databases (§4.6):

- **`tenant_plan`** — `'starter' | 'pro' | 'enterprise'`. `plans.code` (§4.2) is keyed directly off this type; there is no separate surrogate ID. Core's `tenants.plan` column keeps its own **local copy** of this ENUM (§4.6) — the two are kept in lockstep by convention (an operator-driven ENUM migration on both sides, PLAN-4), not by a shared type or a cross-database constraint.
- **`branding_level`** — `'none' | 'logo'`. `plans.custom_branding`'s type. No other table references it.

### 4.2 Tables

#### `departments`

```sql
CREATE TABLE departments (
  id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  code           text NOT NULL CHECK (code <> ''),
  name           text NOT NULL CHECK (name <> ''),
  is_system      boolean NOT NULL DEFAULT false,
  is_active      boolean NOT NULL DEFAULT true,
  record_version bigint NOT NULL DEFAULT 1 CHECK (record_version > 0),
  created_at     timestamptz NOT NULL DEFAULT now(),
  updated_at     timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT uq_departments_code          UNIQUE (code),
  CONSTRAINT chk_system_department_active CHECK (NOT (is_system = true AND is_active = false))
);

CREATE INDEX idx_departments_active ON departments (is_active) WHERE is_active = true;
```

No column changes from the source LLD. This table's entire governance model, lifecycle state machine, and eleven invariants (D-1 through D-11 in the O&M LLD) transfer to this service **unchanged** — they described a global reference entity independent of which process serves it. The only substantive change is D-1's "never tenant-owned" now additionally reads "never Core-owned."

The Operator invariants that govern *who* may write this table and how retirement/immutability are enforced (OP-1 through OP-7 in the O&M LLD) transfer unchanged for the same reason: they describe a role-check (`platform_operator` via `rc.Roles`) and a lifecycle rule (hard-delete block, `is_system` immutability, non-cascading retirement, OP-5's "existing rows are untouched"), none of which depends on which process performs the check. §10 and §5 of this document restate the parts that are load-bearing for the endpoint catalog and security model; nothing in OP-1 through OP-7 is superseded or narrowed by this extraction.

#### `plans`

```sql
CREATE TABLE plans (
  code                      tenant_plan PRIMARY KEY,   -- 'starter' | 'pro' | 'enterprise'
  display_name              text NOT NULL CHECK (display_name <> ''),
  workflow_template_limit   int CHECK (workflow_template_limit IS NULL OR workflow_template_limit >= 0),
  tender_limit              int CHECK (tender_limit IS NULL OR tender_limit >= 0),
  -- CD-16(b): tender_limit = concurrent_tender_limit in Entitlements / Commercial HLD §7.3. Same meaning.
  trial_duration_days       int NOT NULL CHECK (trial_duration_days >= 0),
  sso_enabled               boolean NOT NULL DEFAULT false,
  custom_branding           branding_level NOT NULL DEFAULT 'none',
  audit_query_window_days   int NOT NULL CHECK (audit_query_window_days > 0),  -- CAT-D15: 365 / 1095 / 2555
  llm_token_quota_monthly   bigint CHECK (llm_token_quota_monthly IS NULL OR llm_token_quota_monthly > 0),    -- CD-16a; NULL = unlimited; bigint (values may exceed 2^31)
  api_request_budget_monthly bigint CHECK (api_request_budget_monthly IS NULL OR api_request_budget_monthly > 0), -- CD-16a; NULL = unlimited; bigint
  api_rate_limit_rps        int NOT NULL CHECK (api_rate_limit_rps > 0),                                      -- CD-16a; always finite (IAM HLD §7.3 int NOT NULL)
  feature_set               jsonb NOT NULL DEFAULT '{}',
  -- CD-41: catalog grant consumed by Entitlements → Model Gateway allow-list; tier label only.
  model_tier                text NOT NULL DEFAULT 'basic'
                            CHECK (model_tier IN ('basic', 'standard', 'premium')),
  record_version            bigint NOT NULL DEFAULT 1 CHECK (record_version > 0),
  created_at                timestamptz NOT NULL DEFAULT now(),
  updated_at                timestamptz NOT NULL DEFAULT now()
);
-- Seed (Commercial HLD §6.2 + CD-41 pending Product confirmation + CD-28):
--   starter:    tender 25, trial 14d, sso false, llm 500K, api 250K, rps 10,  audit 365d,  model_tier basic,    feature_set {chat_integrations:true}
--   pro:        tender 250, trial 30d, sso true,  llm 5M,   api 2.5M, rps 50,  audit 1095d, model_tier standard, feature_set {chat_integrations:true}
--   enterprise: tender NULL, trial 30d, sso true, llm 25M,  api 25M,  rps 200, audit 2555d, model_tier premium,  feature_set {require_mfa_all_users_allowed:true, dedicated_workflow_queue:true, chat_integrations:true}
```

**`audit_query_window_days`** (v1.41, **CAT-D15**) is how far back a tenant admin may query the audit log: HLD §6.6's "Audit log query window (UI)" of Starter 1 year / Pro 3 years / Enterprise 7 years, stored as 365 / 1095 / 2555 days, with HLD §7.3's own `int NOT NULL` type. There is no "unlimited" window, so unlike the two limits below it is never `NULL`. It is read by the Audit Log Service from CAT-I2 (Audit LLD §4.2 `tenant_plan_window`, AL-D6) and gates the query window only, never retention: compliance records are kept 7 years on every plan (HLD §13.3). It is operator-editable through CAT-5 like every other entitlement ("all matrix values are configuration, not code", HLD §6.6).

**`llm_token_quota_monthly` / `api_request_budget_monthly`** (v1.47/v1.48, CD-16a) are `bigint` — monthly token/request budgets can exceed INT32_MAX in custom Enterprise deals. `NULL` = unlimited (CAT-D6). CAT-5 rejects a set value of 0 or below (zero budget is a total lockout). Per-tenant overrides above the plan baseline are owned by the Entitlements service (`entitlement_overrides`); this column holds the tier-wide default only.

**`api_rate_limit_rps`** (v1.47/v1.48, CD-16a, IAM HLD §7.3 `int NOT NULL`) is always a finite positive value. There is no "unlimited" per-second rate — a NULL RPS would leave the ingress Envoy without burst protection. CAT-5 rejects 0, negatives, and values above `PlanService.rpsCeiling` (default 10 000, overridable at startup via `WithRPSCeiling`).

**CD-16(b) naming note:** `tender_limit` in this catalog is the same field as `concurrent_tender_limit` in the Entitlements service and Commercial HLD §6.2/§7.3 (concurrent active tenders with an assigned workflow). The catalog column name is `tender_limit` (shipped; renaming would break CAT-I2 consumers). The Entitlements LLD author should confirm the canonical cross-service name before the Entitlements service is built.

**`model_tier`** (v1.50, **CAT-D16**, CD-41) is a catalog grant consumed by the Entitlements service and rendered into the Model Gateway allow-list. Valid values: `"basic"` (Starter), `"standard"` (Pro), `"premium"` (Enterprise) — pending Product confirmation of this mapping. It is `text NOT NULL` because a missing model tier is not a valid plan state. The list of models within each tier is owned by the LLM team; this column holds the tier label only. CAT-5 validates the enum at the service layer and rejects `null` (400 validation_error). `model_tier` is consumed by Entitlements directly from CAT-I2; it is not a `feature_set` entry because it is a discrete scalar category, not an on/off feature flag (CAT-D15's rationale for typed columns applies here too). Residency is not plan-gated and does not appear in any column or `feature_set` entry (CD-37 TL decision). `feature_set` contains paid plan features only — dotted keys (`"llm.refiner.*"` style) are LLM team rollout flags and are rejected by CAT-5 with `400 invalid_feature_value` (CD-45 TL decision).

Per the O&M LLD's own recommendation, the shipped schema uses **nullable limit columns with `NULL = unlimited`** (**CAT-D6**, §16) — `workflow_template_limit`, `tender_limit`, `llm_token_quota_monthly`, and `api_request_budget_monthly` are `NULL` for Enterprise's unlimited tiers. `api_rate_limit_rps` is the only limit that is `NOT NULL` (always finite). CAT-5 rejects a set quota value of `<= 0`; setting a quota to `NULL` is valid and means unlimited.

All six `plans` invariants from the O&M LLD (PLAN-1 through PLAN-6, including PLAN-6's baseline-⊕-override merge rule) and the plan-specific Operator invariants (OP-6, OP-7) transfer to this service unchanged, for the same reason as the department invariants above: they describe a data shape, a PATCH-only write contract, and a read-time merge rule, none of which depends on which process enforces them. §4.6 below restates PLAN-6 in full because this service owns one side of that merge; PLAN-1 through PLAN-5 are otherwise unchanged from the source LLD and are not repeated here.

#### `pending_audit_entries`

The durable hand-off from a CAT-1/CAT-2/CAT-5 commit to Audit Log's AL-5 ingest (§7.6.1, CAT-D14). This is a delivery buffer, not an audit store: a row is deleted as soon as Audit Log accepts it, and Audit Log is the system of record. The DDL below is `pending_audit_entries` as `000001_init_schema` creates it (previously `000002_pending_audit_entries`, folded in by PR #36); since v1.58 `MigrateSchema` then converts it to `platform-audit`'s outbox shape (§4.4). That distinction is what separates it from the local `audit_log` table CAT-D10 rejected.

```sql
CREATE TABLE pending_audit_entries (
  id              uuid        PRIMARY KEY,                -- AL-5 Idempotency-Key: uuidv5(table:id:record_version:updated_at)
  entry           jsonb       NOT NULL,                   -- AL-5 body (tenant_id included since v1.58, §4.4)
  status          text        NOT NULL DEFAULT 'pending'
                  CHECK (status IN ('pending', 'failed')),
  attempts        int         NOT NULL DEFAULT 0,
  last_error      text,                                   -- capped at 1024 chars
  next_attempt_at timestamptz NOT NULL DEFAULT now(),
  created_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX idx_pending_audit_entries_due ON pending_audit_entries (next_attempt_at) WHERE status = 'pending';
```

After `auditoutbox.AdoptAsBuilt` (v1.58, §4.4) the table also carries the library's columns — `tenant_id` (NOT NULL), `idempotency_key` (UNIQUE), `last_outcome`, `failed_at`, `queued_at`, `disposition`/`disposed_at`/`disposed_by`/`failure_id`, `claimed_until` — and `status` admits `'disposed'`. `tenant_id` is always `audit.PlatformTenantID` (`00000000-0000-0000-0000-0000000000b1`), written at enqueue, and `entry` is the full AL-5 body including it. Still no RLS: every entry is platform-owned (§7.6.1). `catalog_admin_app` holds `SELECT, INSERT, UPDATE, DELETE`; this is the one table where it may delete, because delivered rows are removed.

#### `plan_trial_profiles`

Per-plan trial-period limit overrides (v1.57, **CD-51**, Commercial HLD §5.2; created by `000001_init_schema` since PR #36, previously `000003_plan_trial_profiles`). PK is `(plan_code, profile)`. Six rows are seeded — one per `(plan_tier × stored_profile)` combination — with the approved ENT-D6 values (Commercial HLD §5.2, Entitlements LLD §16.1; `ON CONFLICT DO NOTHING`). **NULL here means "inherit the parent plan's value", not "unlimited"** — the inverse of the `plans` table's own NULL semantics (CAT-D6). Later changes go through CAT-5a (`PATCH /api/v1/operator/plans/:code/trial-profiles/:profile`). Every plan read — CAT-I2, CAT-I2a and both CAT-4 forms — returns these rows as `trial_profiles` (v1.62).

```sql
CREATE TABLE plan_trial_profiles (
    plan_code                   public.tenant_plan  NOT NULL REFERENCES plans(code),
    profile                     TEXT                NOT NULL,
    workflow_template_limit     INT                 CHECK (workflow_template_limit IS NULL OR workflow_template_limit >= 0),
    tender_limit                INT                 CHECK (tender_limit IS NULL OR tender_limit >= 0),
    llm_token_quota_monthly     BIGINT              CHECK (llm_token_quota_monthly IS NULL OR llm_token_quota_monthly > 0),
    api_request_budget_monthly  BIGINT              CHECK (api_request_budget_monthly IS NULL OR api_request_budget_monthly > 0),
    api_rate_limit_rps          INT                 CHECK (api_rate_limit_rps IS NULL OR api_rate_limit_rps > 0),
    record_version              BIGINT              NOT NULL DEFAULT 1,
    created_at                  TIMESTAMPTZ         NOT NULL DEFAULT now(),
    updated_at                  TIMESTAMPTZ         NOT NULL DEFAULT now(),
    PRIMARY KEY (plan_code, profile),
    CONSTRAINT chk_trial_profile_name CHECK (profile IN ('trial_specific', 'reduced_plan'))
);
```

**Four trial profiles (Commercial HLD §5.2) — only two are stored here:**

| Profile | Storage | How limits are resolved | Who edits |
|---|---|---|---|
| `trial_specific` | `plan_trial_profiles` row | NULL fields inherit the plan's own value | Operator via CAT-5a |
| `reduced_plan` | `plan_trial_profiles` row | NULL fields inherit the plan's own value | Operator via CAT-5a |
| `full_plan` | **Not stored here** | Entitlements reads the `plans` table directly — no `plan_trial_profiles` row exists | n/a (Entitlements reads the plan row) |
| `custom` | **Not in Catalog** | Entitlements owns `trial_entitlement_overrides`; Catalog has no involvement | Entitlements service |

`chk_trial_profile_name` enforces `profile IN ('trial_specific', 'reduced_plan')` — `full_plan` and `custom` have no DB rows. `domain.TrialProfileFullPlan` is a named Go constant for call sites that need to compare against the string `"full_plan"`; CAT-5a returns `404` when the `:profile` path parameter is `full_plan` (no row to update). `custom` has no domain constant in this service.

The `touch_row` trigger bumps `record_version` and `updated_at` on every UPDATE. `catalog_admin_app` holds `SELECT, UPDATE` (no INSERT/DELETE — the seed rows are fixed; the row count never changes). CAT-5a reads the five limit fields plus `record_version` from the response; CAT-I2, CAT-I2a and both CAT-4 forms include the two stored profiles in the `trial_profiles` map of each `PlanResponse` (NULL values serialised as JSON `null`).

### 4.3 Row-Level Security

**None — by design, not by omission.** Neither `departments` nor `plans` carries a `tenant_id`; `pending_audit_entries` has one since v1.58 (§4.2), but it is the constant platform-scope sentinel, not a tenant boundary. There is no RLS policy on any of them, no `app.tenant_id` GUC to inject, and no `GUCProvider` passed to `pgcommon.NewPool` (§3.3.2). This is the one IAM service in the stack with no RLS layer at all, because both catalog tables are global reference data, not tenant-scoped rows, and every `pending_audit_entries` row is a platform-owned entry whose tenant (the platform-scope sentinel, `audit.PlatformTenantID`) is written at enqueue (§2, §7.6.1, §10.1). Where the source `org_membership_lld_5.md`'s own §4.3 "Tables without RLS" list already named `departments`/`plans`, this document simply confirms that treatment continues unchanged post-extraction.

### 4.4 Migrations

Applied on startup by `platform-pgcommon`'s `migrate.Runner` against the direct (non-PgBouncer) DSN (§3.3.2, §12) from `internal/adapter/outbound/postgres/migrations/`, through `postgres.MigrateSchema` — the one entry point for `main` and every test harness. Since PR #36 (v1.62 docs) there is one:

| Migration | Purpose |
|---|---|
| `000001_init_schema` | Everything: both ENUM types (§4.1), the `departments`/`plans` tables (§4.2) with all columns — including `audit_query_window_days` (CAT-D15), the three metered-quota columns `llm_token_quota_monthly`/`api_request_budget_monthly`/`api_rate_limit_rps` (CD-16), and `model_tier` (CAT-D16, CD-41) — and their corrected seed data (Commercial HLD §6.2 + CD-41 pending Product confirmation + CD-28: Starter 5/25/14d/false/none/365/500K/250K/10/basic/{chat_integrations}; Pro 50/250/30d/true/logo/1095/5M/2.5M/50/standard/{chat_integrations}; Enterprise NULL/NULL/30d/true/logo/2555/25M/25M/200/premium/{require_mfa,dedicated_workflow_queue,chat_integrations}; N-Q7 `chat_integrations` is also applied to existing databases by `000004_chat_integrations`), all four lifecycle triggers (§4.5), the two indexes, and the `catalog_admin_app` role/grants (§10.3). Also the `pending_audit_entries` delivery buffer in its as-built shape (§4.2, §7.6.1) with its due-row partial index and grant, and the `plan_trial_profiles` table (§4.2) with its `touch_row` trigger, `SELECT, UPDATE` grant and the six ENT-D6 seed rows (CD-51). Consolidated while this service was pre-production and no environment had applied an earlier history. |

The schema was previously split across four files (`000001_init_schema`, `000002_triggers`, `000003_roles_grants`, `000004_department_name_immutable_errcode`), consolidated at v1.25 into a single `000001_init_schema`. `000002_pending_audit_entries` was added at v1.40 as an ordinary forward-only migration. `000003_plans_audit_query_window_days` was briefly a separate migration (v1.41) but was folded back into `000001_init_schema` at v1.47 — safe because this service had never been deployed to any environment. `000003_plan_trial_profiles` was added at v1.57 (CD-51) as a forward-only migration. PR #36 (2026-11-23) folded `000002_pending_audit_entries` and `000003_plan_trial_profiles` into `000001_init_schema`. A database that applied the old files records version 2 or 3 in `pgcommon_migrations`; the source no longer has that version, so `migrate.Runner.Up` returns `ErrVersionNotInSource` and startup fails (`TestMigrateSchema_PreConsolidationVersionFailsStartup`). It is never treated as up to date. Such a database is recreated from `000001`. A short-lived `000004_audit_log`/`000005_audit_log_grants` pair existed between v1.9 and v1.10 and was fully reverted (§16, CAT-D10) — not part of the current migration set, mentioned here only so a reader cross-checking the revision history against a live migrations directory does not conclude one is missing.

**`platform-audit` adoption (v1.58).** After the domain migrations, `MigrateSchema` runs `AdoptAuditOutbox`: `auditoutbox.AdoptAsBuilt(AsBuiltCatalogAdmin)` converts the as-built `pending_audit_entries` to the library's shape (the columns in §4.2, and a `platform_audit_compat` trigger that keeps an older pod's inserts valid during a rollout or rollback), then `auditoutbox.ApplySchema` applies the library's own migrations, tracked in `platform_audit_schema_migrations`. The order is fixed — `ApplySchema` refuses an unconverted table — and both are idempotent, so every startup runs them. Both use the migrator DSN (the table owner). Since v1.60 (release N+1, the contract) `auditoutbox.FinishAdoption` runs between them (after `AdoptAsBuilt`, which stays because a fresh database gets the as-built table from `000001`) and drops the compatibility trigger; rolling back to pre-library code needs `auditoutbox.ReinstallCompat` first.

### 4.5 Triggers — `touch_row` and lifecycle guards

Four triggers, ported verbatim from the O&M LLD, live on `departments`; `plans` carries the equivalent `touch_row` behavior for its own `record_version`/`updated_at` bump on every `UPDATE` (CAT-5).

| Trigger | Table | Fires on | Effect |
|---|---|---|---|
| `touch_row` | `departments`, `plans` | `BEFORE UPDATE` | Bumps `record_version` and sets `updated_at = now()` — the mechanism behind every `409 optimistic_lock_conflict` probe (§9.1). |
| `prevent_department_delete` | `departments` | `BEFORE DELETE` | Hard-blocks any `DELETE` unconditionally (D-4) — belt-and-suspenders alongside the withheld `DELETE` grant (§10.3) and CAT-3's `405` at the API layer. |
| `prevent_department_code_change` | `departments` | `BEFORE UPDATE` | Rejects any change to `code` once set (D-2/D-10) — the DB-level backstop for the `422 field_immutable` check `department_handler.go`'s `Patch` already performs on the raw request body. |
| `prevent_system_department_name_change` | `departments` | `BEFORE UPDATE` | Rejects a `name` change while `is_system = true` (D-11), raising `422 system_name_immutable` via `pgcommon.ConstraintName`, per the structured SQLSTATE/constraint metadata the trigger raises with (§4.4). |

`chk_system_department_active` (§4.2's inline CHECK, not a trigger) is what actually raises `422 system_department_cannot_be_retired` when a `PATCH` attempts to set `is_active=false` on a system department — listed here for completeness since CAT-2's sequence diagram (§8.4.2) shows both the trigger-raised and CHECK-raised paths together.

### 4.6 Ownership boundary: what this table is *not*

`plans.feature_set` is the **baseline** — shared by every tenant on a tier. `tenants.feature_flags` (Core's column) is the **per-tenant override delta**. This service never reads or writes `tenants.feature_flags`, has no visibility into any tenant's override state, and computes no "effective" value itself — that merge happens exclusively in Core, at I-8 read time, per PLAN-6's unchanged rule (restated in full at §2.3):

```
effective_features(tenant) = planDefaults(tenants.plan) ⊕ tenants.feature_flags
                              └─ this service's plans row ─┘   └─ Core's own column ─┘
```

`⊕` is the same flat, per-key, override-wins, scalar-only merge as before (PLAN-6(d)) — nested values are still rejected, still at write time (this service rejects a non-scalar `feature_set` value the same way Core rejects a non-scalar `feature_flags` override). **This service owns the left operand only.** Document 1 §4.1 records why the ADR's "`tenant_feature_flags`" shorthand does not imply a third table belongs here.

### 4.7 Data ownership summary

| Table | System of record | Read path | Write path | Backward-compat plan |
|---|---|---|---|---|
| `departments` | **Catalog Service** (was Core) | `GET /api/v1/departments[/:id]` (public); `GET /api/v1/internal/departments` (bulk, Core/Group Mapping cache population) | `POST /api/v1/operator/departments`, `PATCH .../:id`, hard-blocked `DELETE` (all `platform_operator`-only) | Core's FK on `tenant_departments`/dependents becomes an app-level check against a cached copy (§6); no external contract changes |
| `plans` | **Catalog Service** (was Core) | `GET /api/v1/operator/plans[/:code]` (operator); `GET /api/v1/internal/plans` (bulk, Core cache population) | `PATCH /api/v1/operator/plans/:code` (PATCH-only, no create/delete — tier set is fixed to the ENUM) | Core's `fk_tenants_plan` becomes an app-level check (belt-and-suspenders on top of the still-local `tenant_plan` ENUM copy in Core's schema) |
| `pending_audit_entries` | **Catalog Service** (transient; Audit Log is the system of record for the entries themselves) | platform-audit's `auditoutbox.Runner` only (v1.58, §7.6.1) | Enqueued by the CAT-1/CAT-2/CAT-5 repository write in the same transaction; deleted on delivery, or parked `failed` | n/a — new in v1.40 |

### 4.8 Entity-relationship diagram

**Entity-relationship overview.** `departments` and `plans` are both **standalone tables with no foreign key to each other or to any tenant-scoped table** — this is the direct consequence of D-1/PLAN-1's "global, no-`tenant_id`" property (§4.2) and is what makes this the lowest-risk Wave-1 extraction (§2). The two dashed relationships below are **not** database foreign keys; they are the app-level, cache-bounded checks Core/O&M and the Group Mapping Service substitute for the DB FKs (`fk_tenants_plan`, `fk_td_department`, `fk_gdm_department`) each loses once `departments`/`plans` leave their database (§6, §19 step 4). Nothing in this service's own schema — no adapter, no migration — encodes either dashed relationship; they exist only in the consuming services' application code and are shown here purely to make the extraction's referential-integrity trade-off visible in one place. `pending_audit_entries` (v1.40) is likewise standalone: it has no FK to `departments`/`plans` (the audited row is named only inside the `entry` JSON's `target`), so a buffer row never blocks or cascades from a catalog row.

```mermaid
erDiagram
    DEPARTMENTS {
        uuid id PK
        text code "UNIQUE, immutable"
        text name "immutable while is_system=true"
        boolean is_system "immutable"
        boolean is_active
        bigint record_version "optimistic lock; CHECK > 0"
        timestamptz created_at
        timestamptz updated_at
    }

    PLANS {
        tenant_plan code PK "ENUM: starter|pro|enterprise — no create/delete (PLAN-4)"
        text display_name
        int workflow_template_limit "NULL = unlimited (CAT-D6)"
        int tender_limit "NULL = unlimited (CAT-D6)"
        int trial_duration_days
        boolean sso_enabled
        branding_level custom_branding "ENUM: none|logo"
        int audit_query_window_days "CHECK > 0; read by Audit Log (CAT-D15)"
        int llm_token_quota_monthly "NULL = unlimited (CD-16)"
        int api_request_budget_monthly "NULL = unlimited (CD-16)"
        int api_rate_limit_rps "NULL = unlimited (CD-16)"
        jsonb feature_set "baseline only — PLAN-6 merge happens in Core (§4.6)"
        bigint record_version "optimistic lock; CHECK > 0"
        timestamptz created_at
        timestamptz updated_at
    }

    PENDING_AUDIT_ENTRIES {
        uuid id PK "AL-5 Idempotency-Key: AuditKey(table,id,record_version,updated_at)"
        jsonb entry "AL-5 body minus tenant_id"
        text status "pending | failed"
        int attempts
        text last_error "capped at 1024 chars"
        timestamptz next_attempt_at "claim lease / retry backoff"
        timestamptz created_at
    }

    TENANT_DEPARTMENTS {
        uuid tenant_id PK
        uuid department_id PK "app-level check against cached om:departments/gm:departments (soft ref, not FK)"
    }

    TENANTS {
        uuid id PK
        tenant_plan plan "app-level check against cached om:plans (soft ref, not FK); local ENUM copy"
    }

    DEPARTMENTS ||..o{ TENANT_DEPARTMENTS : "activated by (Core / Group Mapping, cache-bounded, not FK)"
    PLANS ||..o{ TENANTS : "assigned to (Core, cache-bounded, not FK)"
```

`TENANT_DEPARTMENTS` and `TENANTS` are Core Org & Membership's own tables (and, for `TENANT_DEPARTMENTS`, the Group Mapping Service's once Wave 2 ships) — shown here only as the far end of the two soft relationships above; their full shape is defined in `org_membership_lld_5.md`, not here.

---

## 5. API Contract

### 5.1 Conventions

- **API version** in the path: every route is under `/api/v1`, including the mesh-only internal routes (**CAT-D8**, §16) — there is no separate prefix-free `/internal/*` namespace.
- All routes sit behind the middleware chain detailed in §8.4.0: `ProtectedMiddlewares` (gateway identity headers) → `IdentityBridgeMiddleware` (role parse) → a route-group role gate (`RequireOperatorRole`/`RequireSystemRole`, where applicable) → an in-handler defense-in-depth re-check (`requireOperator`/`requireSystem`) before any business logic runs.
- The service **trusts the gateway-injected headers** `x-user-id`, `x-tenant-id` (mTLS guarantees they came from the gateway, matching every sibling IAM service's contract) — there is no JWT parsing in this service; `IdentityBridgeMiddleware` only validates header presence/shape and parses `x-tenant-roles` into `rc.Roles`. `x-tenant-id` is required and logged on every request even though this service never consults the parsed value for anything (§10.1, **CAT-D12**, §16).
- Content type `application/json`, enforced by `RequireJSONContentType` ahead of every write route (`415 unsupported_media_type` otherwise, §17). Timestamps are RFC 3339 UTC. Request bodies are capped at 1 MB, checked twice (`Content-Length` pre-check plus `http.MaxBytesReader` for chunked requests, `413 request_entity_too_large` otherwise, §17).
- Errors use the platform-wide `gincommon.ErrorResponse` shape (§17).
- **Mutation and single-resource responses include `record_version`** so clients can round-trip the optimistic-concurrency token (§9.1) — every `departments`/`plans` row carries it, and CAT-2/CAT-5's responses (and `409 optimistic_lock_conflict`'s body) surface the current value directly.
- Three route classes:
  - **Public routes** (`GET /api/v1/departments[/:id]`, CAT-6/CAT-7) — any authenticated caller, no role beyond a valid identity.
  - **Operator routes** (`/api/v1/operator/...`, CAT-1–CAT-5) — `platform_operator`-gated, `RequireOperatorRole` at the route-group level plus an in-handler `requireOperator` re-check.
  - **Internal routes** (`/api/v1/internal/...`, CAT-I1/CAT-I2/CAT-I2a) — mesh-only, `RequireInternalRole` at the route-group level (admits `iam-system` on all routes; admits `commercial-system` only on the plan routes via an explicit allowlist) plus an in-handler defense-in-depth re-check (`requireSystem` for CAT-I1, `requireInternalCaller` for CAT-I2/CAT-I2a); additionally restricted by NetworkPolicy — no external ingress terminates here (§10.4).

### 5.2 Authorization rules per route

**Public routes (CAT-6, CAT-7).** Any authenticated caller may read the full department catalog or a single department by ID — there is no ownership or tenant-scoping concept to check (§2), so the only gate is a valid identity header pair.

**Operator routes (CAT-1–CAT-5).** Every write, and every operator-facing read, requires the `platform_operator` role, parsed from the gateway-injected role header via `rc.Roles`. This is a **service-layer check, not a DB mechanism** (§10.3) — the DB grants `SELECT` broadly and restricts `INSERT`/`UPDATE` to the single `catalog_admin_app` role used for both migrations and app traffic; the role gate that actually decides *who* may call the write endpoints lives entirely in `RequireOperatorRole` plus each handler's own `requireOperator` re-check, mirroring OP-1/OP-6/OP-7's enforcement pattern from the source LLD unchanged.

**Internal routes (`/api/v1/internal/*`, CAT-I1, CAT-I2, CAT-I2a).** Not user-facing. Reachable only from in-mesh service callers behind a NetworkPolicy allow-list. Authorization is layered:

- **CAT-I1** (`GET /internal/departments`): `iam-system` only. `RequireInternalRole()` (group gate) + `requireSystem()` (in-handler re-check). Core, Group Mapping, Audit Log (same namespace, admitted by the existing same-namespace ingress rule).
- **CAT-I2** (`GET /internal/plans`): `iam-system` OR `commercial-system` (CD-19, v1.49). `RequireInternalRole()` (group gate) + `requireInternalCaller()` (in-handler re-check). Core, Group Mapping, Audit Log (as above) + Entitlements (namespace `commercial`, pod `app.kubernetes.io/name=commercial-entitlements`, admitted by the `commercialCallers` NetworkPolicy/AuthorizationPolicy). Entitlements must send `x-user-id: commercial-system` and `x-tenant-roles: commercial-system`.
- **CAT-I2a** (`GET /internal/plans/:code`): same callers and gates as CAT-I2. `RequireInternalRole()` (group gate, same `commercialSystemPlanRoutes` allowlist) + `requireInternalCaller()` (in-handler re-check). Called by Entitlements' `CatalogService.RefreshPlan` on individual plan cache-miss; also available to `iam-system` callers. The Istio AuthorizationPolicy paths include `"/api/v1/internal/plans/*"` alongside `"/api/v1/internal/plans"` (v1.61).

Never by path shape (**CAT-D8**, §16). No JWT parsing, no tenant context to check (§10.4).

### 5.3 Endpoint catalogue

| ID (new) | Old ID | Method & path | Purpose | AuthZ | Cached |
|---|---|---|---|---|---|
| CAT-1 | O-1 | `POST /api/v1/operator/departments` | Create a department | `platform_operator` | invalidates `cat:departments` |
| CAT-2 | O-2 | `PATCH /api/v1/operator/departments/:id` | Update `name`/`is_active`, optimistic-locked. Unchanged behaviour, incl. `400 no_mutable_field` (neither present), `404`, `422 system_department_cannot_be_retired`, `422 system_name_immutable`, `422 field_immutable`, `409 optimistic_lock_conflict` | `platform_operator` | invalidates `cat:departments` |
| CAT-3 | O-3 | `DELETE /api/v1/operator/departments/:id` | Still hard-blocked, `405 Method Not Allowed` — the `platform_operator` gate (`RequireOperatorRole` + an in-handler `requireOperator` re-check, same defense-in-depth pattern as CAT-1/2/4/5) runs *before* the 405, so an unauthenticated/unauthorized caller gets `401`/`403`, never reaching the block (corrected v1.23; this row previously showed no auth gate) | `platform_operator` | — |
| CAT-4 | O-5 | `GET /api/v1/operator/plans[/:code]` | Read the plan catalog or a single tier (operator-facing); both forms include `trial_profiles` (v1.62) | `platform_operator` | list: yes (`cat:plans`); `/:code`: no (direct Postgres read) |
| CAT-5 | O-6 | `PATCH /api/v1/operator/plans/:code` | Update a plan tier, PATCH-only, `record_version`-optimistic-locked | `platform_operator` | invalidates `cat:plans` |
| CAT-5a | *(new, CD-51)* | `PATCH /api/v1/operator/plans/:code/trial-profiles/:profile` | Update trial-period limit overrides for one stored profile (`trial_specific` or `reduced_plan`). `full_plan` returns `404` — no row exists. PATCH-only, `record_version`-optimistic-locked | `platform_operator` | invalidates `cat:plans` |
| CAT-6a | *(new, v1.64)* | `GET /api/v1/operator/departments` | Operator-console read of the global department catalog: same `{items}` body as CAT-6, retired departments included unless `active_only=true`, each item with `record_version` (the CAT-2 token). Exists because CAT-6 is outside `/api/v1/operator/*`, the only prefix an operator token is admitted on. Read-only, no audit entry | `platform_operator` (service identities `403`) | yes (`cat:departments`) |
| CAT-6 | *(undocumented)* | `GET /api/v1/departments` | Global catalog listing, read-only, `active_only` filter applied in-memory after the cache read. Newly catalogued per ADR-0007 Action Item 1 | any authenticated caller | yes (`cat:departments`) |
| CAT-7 | *(undocumented)* | `GET /api/v1/departments/:id` | Single department read. Newly catalogued | any authenticated caller | yes (`cat:departments`) |
| CAT-I1 | *(new)* | `GET /api/v1/internal/departments` | Bulk read, full catalog, for cache population (§5.4, §8.4.8) | mesh-only (`iam-system`) | yes (`cat:departments`) |
| CAT-I2 | *(new)* | `GET /api/v1/internal/plans` | Bulk read, all three tiers, for cache population (§5.4, §8.4.9) | mesh-only (`iam-system` + `commercial-system`, CD-19) | yes (`cat:plans`) |
| CAT-I2a | *(new, v1.61)* | `GET /api/v1/internal/plans/:code` | Single-plan read on individual cache-miss (`CatalogService.RefreshPlan` in Entitlements); same `PlanResponse` shape as one item in CAT-I2 bulk list, `trial_profiles` included (v1.62); `404` for unrecognised code (§5.4) | mesh-only (`iam-system` + `commercial-system`, CD-19) | no (direct Postgres read) |

**Audit side effect.** Every CAT-1/CAT-2/CAT-5 write that commits a change also enqueues one AL-5 audit entry into `pending_audit_entries`, in the same transaction (§7.6.1, CAT-D14); a rejected write, a PATCH that changes nothing, CAT-3 and every read enqueue none. This adds no field to any request or response, and no status code: Audit Log is never called on the request path.

**Explicitly not moving here:** O-4 (`PATCH /api/v1/operator/tenants/:id/feature-flags`) and O-7 (`POST /api/v1/operator/tenants/:id/reassign-owner`) both stay in Core — see Document 1 §2.1 and §4.1.

### 5.4 Key endpoint specifications

#### CAT-1 / CAT-2 — department write validation

CAT-1 (`POST`) requires non-blank `code` and `name` (`400 validation_error` otherwise). `code` must match `^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$` (`domain.ValidateDepartmentCode`; it is not trimmed, so `" OPS "` is rejected rather than stored as a look-alike of `OPS`, since consumers key on `code`), and `name` is trimmed and must be at most 200 characters of valid UTF-8 with no control characters (`domain.NormalizeDisplayName`, also applied to CAT-2's `name`) — a violation is `400 validation_error` with the offending `field` (v1.54). `code` must be unique across the table (`409 duplicate_code` on `uq_departments_code`, D-10). CAT-2 (`PATCH`) accepts only `name` and/or `is_active` in the body — `code`/`is_system` are pre-read from the raw JSON body and rejected with `422 field_immutable` before DTO binding would otherwise silently drop them (§8.4.2); a body with neither mutable field set returns `400 no_mutable_field`; every write carries `record_version` for the optimistic-lock check (§9.1).

#### CAT-5 — `feature_set` and limit validation

CAT-5's `PATCH` body may set any of `display_name` (trimmed, at most 200 characters, no control characters — `domain.NormalizeDisplayName`, v1.54), `workflow_template_limit`, `tender_limit`, `trial_duration_days`, `sso_enabled`, `custom_branding`, `audit_query_window_days` (an integer `>= 1`, v1.41), `llm_token_quota_monthly`, `api_request_budget_monthly`, `api_rate_limit_rps`, or `feature_set`. `workflow_template_limit`, `tender_limit`, `llm_token_quota_monthly`, `api_request_budget_monthly`, and `api_rate_limit_rps` all use a **double-pointer** JSON decode (`parseLimit`, via `json.RawMessage`) to distinguish three states the wire format cannot otherwise express: the field absent (no `SET` clause at all), explicit `null` (`SET ... = NULL`, meaning unlimited, **CAT-D6**), and an explicit integer (`SET ... = <value>`, `400 validation_error` if negative) — this is why `domain.PlanPatch` carries these five fields as `**int` rather than `*int` (§4.2). `feature_set` values must be scalar (string/bool/number/nil); a nested object/array returns `400 invalid_feature_value` naming the offending `key` (PLAN-6(d), §4.6; `domainErrorStatus` maps `ErrInvalidFeatureValue` to `400`, matching §17). `custom_branding` is validated against the `branding_level` ENUM values. A body setting none of these fields returns `400 no_mutable_field`. Every write carries `record_version` (§9.1); a missing or zero value is `400 validation_error`. Only the double-pointer decode (`parseLimit`) happens in `PlanHandler.Patch`; every value check above lives in `PlanService.Patch`, which mirrors the DB `CHECK` constraints so a violation surfaces as a `400` rather than a raw constraint error. The response is the full `PlanResponse` (the same shape CAT-4 and each CAT-I2 item return), including `audit_query_window_days`, `llm_token_quota_monthly`, `api_request_budget_monthly`, `api_rate_limit_rps`, and the new `record_version`.

#### CAT-5a — `PATCH /api/v1/operator/plans/:code/trial-profiles/:profile`

**Purpose (CD-51, v1.57):** edit the five numeric limit overrides for one trial profile row within a plan tier. Only `trial_specific` and `reduced_plan` are valid `:profile` values — both have rows in `plan_trial_profiles`. Requesting `full_plan` returns `404 plan_not_found`; there is no row to update because Entitlements reads the `plans` table directly for tenants on that profile.

**NULL semantics differ from CAT-5:** a `null` body value means "inherit the parent plan's value" (not unlimited). The five editable limit fields are `workflow_template_limit`, `tender_limit`, `llm_token_quota_monthly`, `api_request_budget_monthly`, and `api_rate_limit_rps`. All use the same **double-pointer** JSON decode as CAT-5 (`parseNullableLimit`/`parseNullableLimitInt64` in `PlanHandler.PatchTrialProfile`): field absent → no SET clause; explicit `null` → NULL (inherit plan value); explicit integer → cap. Unlike CAT-5's `api_rate_limit_rps`, the trial-profile column may be NULL (inherited), so sending `null` is valid here.

**Validation:** positive-integer constraints same as CAT-5 (`workflow_template_limit`/`tender_limit >= 0`; `llm_token_quota_monthly`/`api_request_budget_monthly > 0`; `api_rate_limit_rps > 0`). A body with no fields set returns `400 no_mutable_field`. `record_version` is required and must be `>= 1`. Optimistic-lock conflict → `409 optimistic_lock_conflict`.

**Profile taxonomy — why only two profiles are editable here:**

| Profile | Stored in `plan_trial_profiles` | Editable via CAT-5a |
|---|---|---|
| `trial_specific` | Yes — 3 rows (one per plan tier) | Yes |
| `reduced_plan` | Yes — 3 rows | Yes |
| `full_plan` | No — Entitlements reads `plans` row directly | No — `404` |
| `custom` | No — Entitlements owns `trial_entitlement_overrides` | No — not in Catalog at all |

**After-write side effects:** same as CAT-5 — `cat:plans` cache invalidated (delayed double delete), `PlanCatalogChanged` SNS event published (best-effort, logged on failure), AL-5 audit entry enqueued in the same transaction.

**Response:** `TrialProfileResponse` — the five limit fields (nullable) plus `record_version`.

#### CAT-I1 — `GET /api/v1/internal/departments`

**Purpose:** bulk read of the full department catalog, used by Core to populate `om:departments` and by Group Mapping Service to populate `gm:departments` — both are the replacement source for the DB FKs (`fk_td_department`, `fk_gdm_department`) each service loses on the physical split.

**Response:**
```jsonc
{
  "departments": [
    { "id": "uuid", "code": "ENGINEERING", "name": "Engineering", "is_system": true, "is_active": true, "record_version": 3 }
    // ... full catalog, typically dozens of rows
  ],
  "as_of": "2026-08-13T10:00:00Z"
}
```

**Call path:** Core / Group Mapping Service → Catalog Service, mesh-internal, mTLS.
**Latency expectation:** ≤30 ms p99 — small payload (catalog is "a few dozen rows," per the LLD's own department-count note), simple `SELECT *`, no joins.
**Availability implication:** consulted only on a local cache miss, gating **admin/JIT write paths only** (tenant-department activation, dept-membership creation, group-to-department mapping creation) — never a read path, never I-8.
**Why acceptable:** these call sites already tolerate multi-hundred-millisecond admin-write latency today; a 30 ms internal hop is immaterial. See §9.3 for the failure-mode table.

#### CAT-I2 — `GET /api/v1/internal/plans`

**Purpose:** bulk read of the three-tier entitlement catalog, replacing Core's local `SELECT * FROM plans` as the source for `om:plans`, which feeds `planDefaults(plan)` in I-8's effective-features merge (§4.6). Since v1.41 it is also the Audit Log Service's source for the plan→query-window map (`audit_query_window_days`, CAT-D15), which Audit Log caches on its own side (AL-D6) rather than calling per query.

**Response:**
```jsonc
{
  "plans": [
    { "code": "starter", "display_name": "Starter", "workflow_template_limit": 5, "tender_limit": 25,
      "trial_duration_days": 14, "sso_enabled": false, "custom_branding": "none", "audit_query_window_days": 365,
      "llm_token_quota_monthly": 500000, "api_request_budget_monthly": 250000, "api_rate_limit_rps": 10,
      "feature_set": {}, "record_version": 3 },
    { "code": "pro", ..., "record_version": 2 },
    { "code": "enterprise", "workflow_template_limit": null, "tender_limit": null, ..., "record_version": 5 }
  ],
  "record_versions": { "starter": 3, "pro": 2, "enterprise": 5 }
}
```

Each plan item carries its own `record_version` (the same `PlanResponse` shape CAT-4 returns — this endpoint reuses it rather than defining a second, near-identical DTO) *in addition to* the top-level `record_versions` map, which exists so a consumer building `om:plans` can check "is my cached copy of tier X stale" in one lookup without scanning `plans[]` first. The per-item field is redundant with the map but harmless and backward-compatible — a consumer may use either. As of CD-16 each item also carries `llm_token_quota_monthly`, `api_request_budget_monthly`, and `api_rate_limit_rps` (all nullable `int`, `null` = unlimited); existing consumers that decode without `DisallowUnknownFields` ignore them transparently.

Each plan item also carries `trial_profiles` (CD-51): an object keyed by `trial_specific` and `reduced_plan`, each with the five limit fields (`NULL` = inherit the plan's value) and its own `record_version`. CAT-I2a and both CAT-4 forms return the same object (v1.62); the example above omits it for brevity.

**Call path:** Core → Catalog Service, and (since v1.41) Audit Log Service → Catalog Service, both mesh-internal as `iam-system`.
**Latency expectation:** ≤30 ms p99 — three rows, no joins.
**Availability implication:** consulted only on an `om:plans` cache miss (600 s TTL, so misses are rare in steady state); **not** on I-8's SQL join (the merge is a projection-layer operation, already decoupled from the join before this ADR).
**Why acceptable:** `om:plans`'s existing 600 s TTL was sized for exactly this kind of occasional refresh; a plan-catalog edit is an operator action, not a request-rate event.

Both internal endpoints are **read-only, side-effect-free, and idempotent** by construction (`GET`s over an immutable-until-next-write snapshot) — there is no ordering, retry, or idempotency-key concern on either.

### 5.5 Status codes

| Code | When |
|---|---|
| `200` | Successful read/update |
| `201` | CAT-1 create success |
| `400` | Malformed request — missing/blank required field, invalid limit value, too-large negative, `audit_query_window_days` below 1, negative `llm_token_quota_monthly`/`api_request_budget_monthly`/`api_rate_limit_rps` (null = unlimited is accepted), missing/zero `record_version`, no mutable field (`no_mutable_field`), non-scalar `feature_set` value (`invalid_feature_value`), bad UUID path param (`invalid_uuid`) |
| `401` | Missing/invalid identity headers (`missing_identity_headers`) |
| `403` | Caller authenticated but lacks the required role (`insufficient_role`) |
| `404` | Department/plan not found within scope (`department_not_found`/`plan_not_found`) |
| `405` | CAT-3's hard-blocked `DELETE`, or any route hit with a disallowed verb (`method_not_allowed`) |
| `409` | Optimistic-lock conflict (CAT-2/CAT-5) or a unique-constraint conflict (CAT-1, `duplicate_code`) |
| `413` | Request body exceeds the 1 MB cap (`request_entity_too_large`) |
| `415` | `Content-Type` is not `application/json` on a write route (`unsupported_media_type`) |
| `422` | Semantically invalid — immutable field (`field_immutable`), system-department lifecycle rule (`system_department_cannot_be_retired`, `system_name_immutable`). A non-scalar `feature_set` value is `400`, not `422` (§17; corrected — this row previously listed it here) |
| `503` | DB/cache dependency unavailable (`db_unavailable`/`dependency_unavailable`) |

The full machine-readable error taxonomy, including every code's HTTP status and any extra response field, is in §17.

---

## 6. Caching Design

### 6.1 Keys, values, TTLs

| Key | Owner | Value | TTL | Invalidated by |
|---|---|---|---|---|
| `cat:departments` | Catalog Service (local) | full department catalog | 60 s (short — this service's own DB is the true source; the cache mainly shields its own read replicas from `GET /api/v1/departments` traffic) | any CAT-1/CAT-2 write |
| `cat:plans` | Catalog Service (local) | full plan catalog | 60 s | any CAT-5 write |
| `om:departments` | **Core** (new key — the O&M LLD's own cache table, §6.1 of that document, never carried a department-catalog entry under any name; Core previously read `departments` directly given its small size, and this key is introduced by this extraction) | full department catalog, as returned by CAT-I1 | 600 s (matched to catalog change rate — operator-driven, rare) | none actively pushed from Catalog Service (no fan-out); self-heals on TTL expiry, exactly like every other cache in the O&M LLD (CACHE-3) |
| `om:plans` | **Core** (unchanged name, new source) | full plan catalog, as returned by CAT-I2 | 600 s (unchanged from today) | same — TTL self-heals, no active push |
| `gm:departments` | **Group Mapping Service** (new) | full department catalog, as returned by CAT-I1 | 600 s | same posture |

**Invalidation is a delayed double delete (v1.54).** A write deletes its `cat:*` key right after the commit and again `cacheRedeleteDelay` (2 s) later (`internal/core/service/cache_invalidation.go`), both on a context detached from the request. Without the second delete, a read that loaded the catalog from Postgres just before the write committed could `SET` that stale copy just after the first delete and serve it for the whole 60 s TTL, even though `DepartmentCatalogChanged` had already told consumers to reload. A failed delete is logged (`… cache invalidation failed`) rather than discarded; the TTL remains the backstop (CAT-FAIL-1).

### 6.2 Propagation delay and reconciliation

**Deliberate no-active-invalidation design, matching the O&M LLD's own established posture (CACHE-3, and explicitly the PLAN-3 precedent for `om:plans` today):** a Catalog Service write does **not** push an invalidation to Core or Group Mapping Service. This is a conscious continuation of the existing pattern — O&M's LLD already accepts a bounded propagation delay for a `plans` catalog edit, explicitly to avoid a tenant-wide `SCAN`-and-evict fan-out.

**Reconciling the two propagation-delay figures in the source LLD.** PLAN-3 states "Operators should expect up to ~5 min for a plan-catalog change to be universally visible, not immediate" — this is the *expected-case* number: a randomly-timed edit sees, on average, half of the `om:plans` 600 s TTL elapse before the next read re-populates the cache (600 s / 2 ≈ 5 min). The **worst case** implied by the same TTL is the full 600 s (10 min), which is the figure this document uses when stating a hard bound (§16, CAT-D3) rather than an expectation — the two numbers describe the same mechanism from two different vantage points, not a discrepancy. Separately, and **not fully carried over from the source LLD**, PLAN-3 also notes that evicting `om:plans` does **not** actively evict Core's per-user `om:memberships:{tenant}:{user}` projection: an already-cached user's entitlements only pick up a `plans` edit at their *next* I-8 back-fill, gated by that key's own 300 s TTL. This second hop is entirely Core's concern — this service has no visibility into `om:memberships` — but it is the reason the source LLD's "~5 min" figure is best read as an end-to-end, two-cache estimate rather than just `om:plans`'s own TTL/2; anyone setting operator expectations off this document should account for that additional hop, not just the `om:plans`/`om:departments` layer described here.

The same TTL-only reasoning now additionally covers cross-service propagation: **a webhook-based active-invalidation option was considered and deferred** (tracked as a decision-register item, §16) — it would shrink the staleness window from the 600 s TTL to near-zero, at the cost of Catalog Service needing to know its consumers' identities and cache-invalidation endpoints, which is exactly the kind of coupling this decomposition is trying to remove. TTL-only is the shipped design; a push-based option remains available if operational experience shows the window is a real problem.

### 6.3 Stale-if-error fallback

**Cold-cache-plus-dependency-down mitigation (addresses Document 1 §12's risk item):** each consuming service (Core, Group Mapping) additionally maintains a longer-TTL "stale-if-error" fallback key (`om:departments:stale`, `om:plans:stale`, `gm:departments:stale`; 24 h TTL, refreshed opportunistically on every successful CAT-I1/CAT-I2 call) that is served **only** when the primary key has expired **and** the live call to Catalog Service fails. This converts "Catalog Service is down and my cache just expired" from a hard failure on the consuming service's write path into a serve-stale-with-a-logged-warning outcome, bounded at 24 hours — well inside any reasonable Catalog Service MTTR (**CAT-D4**, §16).

### 6.4 Department retirement staleness and cache failure mode

**The same TTL-bounded staleness has a sharper implication for `departments` than for `plans`, worth calling out separately (CAT-D7, §16): it now governs a correctness-adjacent access gate, not just an entitlement value.** Core's D-5/TD-1 rule — a retired department (`is_active = false`) may not receive new `tenant_departments` activations or `dept_memberships` — was previously enforced against a live row (checked in the same request as the FK-guaranteed existence check); it is now enforced against the cached `om:departments` snapshot (§4.7, §19 step 4). Practically: an operator who retires a department in Catalog Service should expect Core (and Group Mapping, via `gm:departments`) to keep accepting new activations/mappings against it for up to the consuming cache's TTL (600 s, or up to 24 h in the stale-if-error fallback case above) before the retirement is actually honored tenant-side. This is a materially different risk profile than a stale `plans` read, which self-corrects at the user's next lookup with no lasting side effect — a department wrongly accepted as active during the staleness window produces real `tenant_departments`/`dept_memberships`/`group_dept_mappings` rows that, per D-6/OP-5, are **not** automatically cleaned up once the retirement does propagate. An operator retiring a department for a hard business reason (not just tidying an unused entry) should treat this window as an operational constraint to plan around, not a cosmetic delay. This flow is worked through end-to-end at §8.1.

**Cache failure mode within this service itself.** `cat:departments`/`cat:plans` is advisory (**CAT-FAIL-1**, §9.4); a miss or a Valkey outage falls through to Postgres, never to a wrong answer — see §8.3 for the read-through mechanism and §9.3 for the full failure matrix.

---

## 7. Event Architecture

This service **publishes exactly one event type — `DepartmentCatalogChanged`, on CAT-1/CAT-2 writes only — and consumes none.** It carries no transactional outbox, unlike every other IAM service (HLD §4.1): the one event is a fire-and-forget advisory cache-invalidation hint (§7.2). **Plan writes (CAT-5) and every read produce no event.** The durable AL-5 audit entry every CAT-1/CAT-2/CAT-5 write produces (§7.6.1) is a direct write to Audit Log over HTTP, not an event on any bus, so it changes none of this. The subsections below cover each of the platform's standard event-architecture checklist items in the same order every sibling LLD does, stating "N/A, and here is why" where one doesn't apply.

### 7.1 Inbound — SQS consumers

**None.** This service subscribes to no SNS topic and runs no SQS consumer. There is no external event this service needs to react to: it has no `tenant_id` column anywhere in its schema (§2.2), so it has nothing to key a tenant-lifecycle cascade off in the first place — unlike the Group Mapping Service (Document 3 §10.1), which does hold tenant-scoped rows and therefore does subscribe to the tenant-offboarding relay. Confirmed this is a deliberate absence, not an oversight: every table this service owns is global, and a global catalog row is never invalidated by a tenant's lifecycle.

Consequently this service has **no `processed_events` table** — the dedup ledger every other IAM service carries for at-least-once SQS delivery (HLD §9.3) has nothing to dedup here.

### 7.2 Outbound — SNS topics and event types

**One event, conditionally.** When `CATALOG_SNS_TOPIC_ARN` is set (staging/production, after infra provisions the `iam-catalog-events` SNS topic), this service publishes `DepartmentCatalogChanged` to that topic after every successful CAT-1 or CAT-2 write.

| Event | Trigger | Topic | Consumers |
|-------|---------|-------|-----------|
| `DepartmentCatalogChanged` | CAT-1 create, CAT-2 patch/retire | `iam-catalog-events` | org_membership via `catalog-orgm-q` → clears `om:departments`; group-mapping via `catalog-groupmap-q` → clears `gm:departments` |

**One event type, not one per change.** Creates, renames and retires are all `DepartmentCatalogChanged`, told apart by the payload's `change_type` (`created` | `renamed` | `retired`, §7.3). There are no separate `DepartmentCreated`/`DepartmentUpdated` event types on the wire; `port.DepartmentCreated` etc. are `change_type` values, not event names.

**Plan event (v1.45/CD-16).** CAT-5 (`PATCH /operator/plans/:code`) publishes `PlanCatalogChanged` to `iam-catalog-events` after every successful write (same SNS topic, same best-effort fire-and-forget semantics as `DepartmentCatalogChanged`). Besides the SNS publish, it deletes this service's own `cat:plans` key and enqueues its audit entry (§7.6.1). Consumers of the plan catalog (`om:plans`) may now invalidate immediately on receipt rather than waiting for their TTL. Audit Log's `config.plan.updated` is separate: it is an AL-5 direct-write entry, which this service sends for every CAT-5 write (§7.6.1, v1.40).

**Wire format:** CloudEvents 1.0 JSON envelope whose `data` is **Glue-framed**, like every other IAM producer (§7.3, §7.4.1); `EventType: DepartmentCatalogChanged` SNS MessageAttribute (required by SQS filter policies on downstream queues). There's no transactional outbox; publish is fire-and-forget and fail-open. It runs after the commit, inside the request, on a context detached from the request's cancellation (a client that disconnects does not drop the event) and bounded by `eventPublishTimeout` (3 s), so a hung SNS call cannot hold the CAT-1/CAT-2 response for the 30 s request deadline (v1.54). A publish failure, including a payload that fails schema validation, is logged (`DepartmentCatalogChanged publish failed`, and by the platform-events publisher, which now gets the service logger) but never fails the write. The cache TTL (§6) is the correctness backstop.

**When `CATALOG_SNS_TOPIC_ARN` is unset** (local dev, pre-infra environments): `NoopEventNotifier` is wired instead — zero external dependencies, publish is a no-op. The service starts and operates normally; consumers fall back to TTL-only propagation.

**No outbox, but the same wire contract:** unlike every other IAM service that publishes SNS events, this service does not use the transactional-outbox pattern (HLD §4.1) — the `DepartmentCatalogChanged` notification is an advisory cache-invalidation hint, not a lifecycle event with at-least-once delivery guarantees. A missed delivery self-heals within the `cat:departments` 60s TTL. This is a deliberate trade-off: the outbox pattern requires a `processed_events` ledger, an outbox-runner worker, and `platform-events` wiring — none of which are justified for a hint that is already recoverable by TTL. (The audit delivery added at v1.40 — `platform-audit`'s outbox Runner since v1.58 — is not an event outbox runner: it delivers `pending_audit_entries` rows to AL-5 over HTTP and never touches SNS, §7.6.1.) The *wire* contract is not exempt, though: consumers see the same Glue-framed, schema-registered envelope they get from every IAM topic, so no consumer needs a per-topic special case (v1.37).

### 7.3 Serialization format

`DepartmentCatalogChanged` is serialized as a **CloudEvents 1.0 JSON envelope** — the same envelope convention every other IAM service uses (HLD §9.2):

```jsonc
{
  "id":              "<uuid-v4>",
  "type":            "DepartmentCatalogChanged",
  "source":          "iam-catalog-admin",
  "specversion":     "1.0",
  "datacontenttype": "application/json",
  "time":            "2026-09-16T10:30:00Z",
  "subject":         "departments",
  "dataschema":      "<glue schema version uuid>",
  "data":            "<base64>"
}
// data = base64( [0x03][0x00][16-byte schema version UUID] + payload JSON ),
// payload = the registered DepartmentCatalogChanged schema:
// { "department_id": "<uuid>", "code": "ENGINEERING",
//   "change_type": "retired" }      // "created" | "renamed" | "retired"
```

The SNS message additionally carries a **`EventType: DepartmentCatalogChanged` MessageAttribute** (String type) — required by the SQS filter policies on `catalog-orgm-q` and `catalog-groupmap-q` so only department events are delivered to those queues.

**Glue wire-format header** (§7.4.1). Consumers wire a decode-only Glue codec (`events.WithConsumerCodec`) that strips the 18-byte header, the same one they use for every other IAM topic. platform-events only calls it when `dataschema` is set, so a dev-mode plain-JSON message (no registry configured) still decodes.

This service consumes **no** inbound events — no serialization format applies for consumption.

### 7.4 AsyncAPI / schema governance participation

This service ships `api/asyncapi.yaml` (embedded into the binary at compile time via `api/embed.go` and served unauthenticated at `GET /asyncapi.yaml`) and, since v1.37, participates in the `platform-schemagov` pipeline like every sibling. `schema-gov extract` derives `internal/adapter/outbound/events/schemas/department_catalog_changed.json` from `DepartmentCatalogChangedPayload`; the file is OPEN (`additionalProperties: true`) and passes all 8 `validate` passes. CI gates drift with `extract --check` (`validate-test.yml`). `schema-registry.yml` validates, diffs and registers it into the single-producer `iam-catalog-events` Glue registry (a PascalCase staged copy, `.github/scripts/stage-produced-event-schemas.sh`). `schema-prune.yml`, `freeze-watchdog.yml` and `schema-health-quarterly.yml` come across from the siblings unchanged. The event is still an advisory hint, not a lifecycle event; registration governs its *shape*, not its delivery guarantee. Formal HLD §9.4 catalogue entry remains a separate step (CAT-EVT-5).

**Event contract:**

| Field | Value |
|-------|-------|
| Event type | `DepartmentCatalogChanged` |
| Producer | `iam-catalog-admin` |
| SNS topic | `iam-catalog-events` |
| Consumers | `iam-org-membership` via `catalog-orgm-q`; `iam-group-mapping` via `catalog-groupmap-q` |
| Trigger | Every successful CAT-1 (`POST /operator/departments`) or CAT-2 (`PATCH /operator/departments/:id`) write |
| Delivery | Fire-and-forget, fail-open — missed delivery self-heals within 60s TTL |
| Filter policy | `{ "EventType": ["DepartmentCatalogChanged"] }` on both SQS subscriptions, raw message delivery |
| Schema | `DepartmentCatalogChanged` in Glue registry `iam-catalog-events`, OPEN, BACKWARD compatibility |

#### 7.4.1 AWS Glue Schema Registry

**Glue-framed since v1.37, the same as every other IAM producer.** The notifier's SNS publisher is built with `events.WithCodec(ValidatingCodec(GlueCodec))` (`internal/adapter/outbound/events/`):

- **`ValidatingCodec`** checks the payload against the embedded schema before anything else. A violation is never published under the schema's version; the error goes back to `DepartmentService.notify()`, which logs and discards it.
- **`GlueCodec`** prepends `[0x03][0x00][16-byte version UUID]`, and platform-events sets `dataschema` to that UUID.
- **Versions are resolved once, at startup, by definition.** `glue:GetSchemaByDefinition` is called with this binary's embedded schema in exactly the compact form `schema-gov register` uploads (`registeredDefinition`, Python-parity-tested), and the result must be `AVAILABLE`. There's no refresher and no per-event Glue call. The registry's *latest* is never used, because it runs ahead of the code when a schema is registered before deploy or after a rollback.
- **An unregistered definition fails startup.** A deploy that outran `schema-registry.yml` self-heals on the first restart after registration; `make schema-verify` checks it before deploy.

**Configuration.** `GLUE_REGISTRY_NAME=iam-catalog-events` is required alongside `CATALOG_SNS_TOPIC_ARN` outside dev (`validateRequiredEnv`, which keys on "not dev", so the chart's `APP_ENV=prod` is covered). In dev an unset registry falls back to `NoopCodec` (plain JSON, still validated). The IRSA role needs `glue:GetSchemaByDefinition` on the registry and its schemas; the chart opens egress on 443 only when the topic is set (`deploy/messaging/sns_infrastructure.tf.example`, `deploy/helm`).

**Tests.** Unit tests cover the codec (header byte layout, lookup by definition, non-`AVAILABLE`/unregistered/Glue-error startup failures, validation). The floci integration suite (`test/integration`, part of `make test-ci` and the coverage merge) proves on the wire that `dataschema` equals the registered version and `data` carries the header. It also covers a platform-events consumer with a decode-only codec getting the plain payload, a schema violation never reaching the queue, and an unregistered definition failing `NewGlueCodec`.

### 7.5 Event propagation behavior

A `plans`/`departments` write is visible to this service's own `GET` endpoints immediately (post-commit, before any cache consideration) and to Core/Group Mapping's cached copies within the TTL window (§6) — the TTL is the correctness guarantee (**CAT-D3**, §16). For **departments only**, `DepartmentCatalogChanged` (§7.2), when the topic is configured, lets consumers clear their cache sooner; it is advisory and may be lost (CAT-EVT-4). For **plans**, there is no event, so TTL is the only propagation path.

### 7.6 Audit

Every write (CAT-1, CAT-2, CAT-5) is, by the same convention the source LLD already established for the analogous group-mapping `PUT`s (P15-5) and for `TenantSettingChanged`, an **audit-relevant** action — the kind of thing the platform's Audit Log Service exists to record. This document previously asserted those entries were "shipped to the platform's Audit Log service... via whatever synchronous or async audit-write path the shared `platform-gincommon` middleware already provides." That overstated what exists, on both sides of the claim:

- **The Audit Log Service is real (HLD §5.7)** — its own `audit` RDS database, 3 replicas, append-only, consuming SNS bus events from every IAM/domain service. Its §9.4 catalog-scope note further names a **"direct audit write"** category for entry types that are *not* bus events — `TenantSettingChanged`, `TenantIdpConfigChanged`, `cross_tenant_access` — which CAT-1/CAT-2/CAT-5 would belong to by the same pattern, since this service, like Org & Membership's realm-setting changes, produces no audit-grade event for these writes: CAT-5 produces no event at all, and CAT-1/CAT-2's `DepartmentCatalogChanged` is a fire-and-forget cache hint carrying no actor, before/after values or delivery guarantee (§7.2, §7.7).
- **But no LLD on the platform specifies that direct-write mechanism's actual contract** — no ingest endpoint, no client port, no schema — and no `iam-audit-log` repository exists to call. Checked directly against `org_membership_lld_5.md`, the platform's most mature, most rigorously self-audited LLD: it documents three outbound client ports (`port.UserProfileClient`, `port.WorkflowClient`, `port.RealmProvisionerClient`) in full, including a dedicated rev-1.25 "second audit pass (config/ports)" that explicitly confirmed "the three outbound clients are now all defined+configured symmetrically, and no other referenced port/config is undocumented" — and it has **no audit client either**, despite referencing "writes a `TenantSettingChanged` audit entry" dozens of times. This is a platform-wide gap between the HLD's stated architecture and every service's actual integration, not something specific to this document.

**This service does not build a local stand-in for that mechanism (CAT-D10, §16).** CAT-1/CAT-2/CAT-5 writes today produce no durable, queryable audit record beyond structured request logging (`gincommon.ObservabilityMiddlewares`) — the same posture O&M's own operator writes have, since O&M's LLD also never specifies a durable store for the "audit entry" it references. Once the Audit Log Service's direct-write contract is actually specified, this service should call it the same way — that is the intended fix, tracked as an open item (§16), not resolved by this document inventing a one-off table against a contract that doesn't yet exist. **Update (v1.40):** that contract now exists (Audit LLD AL-D1), and this service integrates against it. The shipped design is §7.6.1 (CAT-D14); CAT-Q7 is resolved.

#### 7.6.1 Audit delivery to Audit Log AL-5 (CAT-D14, shipped v1.40; platform-audit since v1.58)

> **v1.58:** delivery is platform-audit's outbox (`auditoutbox.Enqueuer` in the write's transaction, `auditoutbox.Runner` in the pod), not the hand-rolled drainer this section was written for. The guarantees below hold (same transaction, same keys, at-least-once, never on a request path). Where this section names the drainer's own parts — `AuditDeliveryService`, `ClaimDue`/`Mark*`, the AL-5 client, `AUDIT_PLATFORM_TENANT_ID`, its classification — read the v1.58 revision row: the library's Runner, its §6.4 classification (401/403 wait as `not_admitted`, skew waits), `audit.PlatformTenantID` at enqueue, and `catalog-admin-config audit-admin` for parked rows.

Every CAT-1, CAT-2 and CAT-5 write now produces a durable audit entry in Audit Log, through its AL-5 direct-write ingest (`POST /api/v1/internal/audit-entries`, Audit LLD rev 0.13, AL-D1). This closes CAT-Q7.

**Tenant scope (decided by Audit Log, 2026-09-24).** AL-5 requires a `tenant_id`, and every Catalog write is global. Audit Log resolved this by introducing a **platform-scope tenant sentinel**: global Catalog configuration entries are platform-owned, tenant-facing AL-1 queries never return them, and operator-facing audit access can query them explicitly. Catalog sends that sentinel as `tenant_id` (and `x-tenant-id`) on every entry. Audit Log published the value in rev 0.15 (§10.3, AL-D14): `00000000-0000-0000-0000-0000000000b1`, named `platform_tenant`. It is still configuration here, `AUDIT_PLATFORM_TENANT_ID` (§12), not a constant compiled into this service, because Audit Log owns the value; the Helm chart sets it by default. It is stamped at delivery time rather than stored in each row.

**Mapping.** `source_event_type` is Catalog's own entry name, used only for AL-5 provenance. It is **not** an SNS event; the one SNS event this service publishes (`DepartmentCatalogChanged`, §7.2) is a cache hint, unrelated to this.

| Write | `entry_type` (Audit-owned) | `source_event_type` | `action` | `target` | `metadata` |
|---|---|---|---|---|---|
| CAT-1 `POST /operator/departments` | `config.department.created` | `DepartmentCreated` | `create` | `{type: "department", id: <department uuid>}` | `{code, name, is_system, is_active, record_version}` |
| CAT-2 `PATCH /operator/departments/:id` | `config.department.updated` | `DepartmentUpdated` | `update` | `{type: "department", id: <department uuid>}` | `{code, changes: {name?, is_active?}, record_version}`, each change `{from, to}` |
| CAT-5 `PATCH /operator/plans/:code` | `config.plan.updated` | `PlanUpdated` | `update` | `{type: "plan", id: <plan code>}` | `{changes: {<field>: {from, to}, "feature_set.<key>": {from, to}, …}, record_version}` |
| CAT-5a `PATCH /operator/plans/:code/trial-profiles/:profile` | `config.plan.trial_profile.updated` | `TrialProfileUpdated` | `update` | `{type: "plan_trial_profile", id: "<plan code>:<profile>"}` | `{plan_code, profile, changes: {<limit field>: {from, to}, …}, record_version}` |

Renames and retires both map to `config.department.updated`, told apart by which keys appear under `changes`. For `feature_set`, an added key has `from: null` and a removed key has `to: null`. CAT-3 (`DELETE`, always `405`) and every read produce no entry. A rejected write (`400`/`403`/`409`/`422`) produces none either, since the entry is written inside the write's own transaction. A PATCH that re-sends the current values commits no change: the `touch_row` trigger only fires `WHEN (OLD.* IS DISTINCT FROM NEW.*)`, so `record_version` isn't bumped, and no entry is recorded (the diff is empty).

**Who appears as the actor, and who can see it (v1.64, OP-FE-Q11).** The actor is `{type: "user", id: <operator x-user-id>}`; `iam_system` (`SystemActorID`) is used only when a write carries no user identity, which the operator routes never allow (service identities get `403`). No new actor type exists. Every entry is stamped with the platform-scope tenant, so a tenant's Owner never sees these entries in a tenant-scoped audit query; operator-facing audit access queries them explicitly. Operator writes to tenant flags (O-4) and owner reassignment (O-7) are Core's and are audited there, not here.

**Other AL-5 fields.** `actor` is `{type: "user", id: <x-user-id>}`, since every write route is operator-only (§10). A write with no operator identity is recorded as the `iam_system` actor (`…0000a1`); in practice that means only direct repository use in tests, since as of v1.54 the operator routes refuse the `iam-system` service identity (§10.3), so no HTTP write reaches the repository without a user. `ip_address`, `user_agent` and `trace_id` come from the request (the gateway's client IP, `User-Agent`, and the request span). `occurred_at` is the row's post-write `created_at`/`updated_at`. `source_service` is `iam-catalog-admin`. The `Idempotency-Key`, which is also the buffer row's primary key, is `uuidv5(<catalog namespace>, "<departments|plans>:<id or code>:<record_version after the write>:<updated_at, µs>")`. It is minted once, at enqueue, so every retry reuses it. `record_version` alone would not be enough. It is unique per change only while history moves forward: after a database restore to an older backup, the next edit would reuse a `record_version` Audit Log already holds, and AL-5 would answer it as a replay (`200`) and silently drop the new change. The trigger-set `updated_at` never repeats across a restore (v1.42). **Metadata is capped at AL-5's 8 KiB limit** (over it, AL-5 answers `422 metadata_too_large` and the change would never be recorded). An oversized entry drops its before/after values and records `truncated: true` plus the sorted `changed_fields`, or just `changed_field_count` if even that list is too long. That happens for a CAT-5 patch replacing a very large `feature_set`, or a very long department name.

**How it is built.**
- **Enqueue, in the write's transaction.** `DepartmentRepository.Insert`/`Update` and `PlanRepository.Update` do three things in their one `withPool` transaction: they row-lock the pre-image (`SELECT … FOR UPDATE`, update paths only), run the existing write, and insert the `pending_audit_entries` row (`ON CONFLICT (id) DO NOTHING`). The before/after diff is pure domain logic (`domain.DepartmentCreatedAudit`/`DepartmentUpdatedAudit`/`PlanUpdatedAudit`). The caller identity reaches the postgres adapter as a `domain.AuditRequest` on the request context: `IdentityBridgeMiddleware` attaches it through `port.WithAuditRequest`, because the adapter may not import `requestctx`. Neither the repository ports nor the services changed signature, so no `TxRunner` seam was needed.
- **Deliver, in the background.** A drainer goroutine in every server pod (`cmd/catalog-admin-config/audit_delivery.go`) calls `AuditDeliveryService.DrainOnce` every `AUDIT_DELIVERY_INTERVAL` (5 s). It claims up to `AUDIT_DELIVERY_BATCH_SIZE` (50) due rows with `FOR UPDATE SKIP LOCKED` (so replicas never double-claim). The claim **leases** each row for batch size × `AUDIT_LOG_TIMEOUT` + 30 s (280 s by default). Rows are delivered one after another, so the lease must outlast the whole batch; otherwise a row near its end would be re-claimed and re-sent by another replica while still waiting its turn (v1.42). For each row it POSTs to AL-5 (`internal/adapter/outbound/auditlog`):
  - `201`/`200` deletes the row.
  - `429`/`5xx`/a transport error leaves the row pending. `MarkRetry` replaces the lease with the backoff, `min(2^attempts s, 5 min)`.
  - Any other `4xx` parks the row as `failed`.
  - A row whose stored entry can't be decoded is parked `failed` inside the claim, so it can't block the rows behind it.
  A batch delivered in full drains again at once, so a backlog clears quickly once Audit Log recovers. A batch with any failure waits for the next tick instead, so an outage isn't hammered with the whole backlog back to back (v1.42). The client calls AL-5 as the `iam-system` principal (`x-user-id: …0000a1`, `x-tenant-roles: iam-system`, `x-tenant-id: <platform sentinel>`), with the same mesh mTLS as every internal call. It uses an `otelhttp` transport, so each delivery is a client span.
- **Disabled until configured.** With `AUDIT_LOG_BASE_URL` unset the drainer doesn't start (one startup warning), and entries accumulate durably, to be delivered once the URL is set. So nothing is lost if Catalog deploys before Audit Log. The backlog gauge is still reported, and `iam_catalog_admin_audit_delivery_enabled` is `0`, so a production deploy that forgot the URL still raises `IAMCatalogAdminAuditDeliveryStalled` (v1.42). With the URL set, `AUDIT_PLATFORM_TENANT_ID` must be a non-nil UUID or startup fails (`validateRequiredEnv`).

**Why a durable buffer rather than Audit Log's fire-and-forget in-memory retry.** A pod restart must not lose an audit entry, unlike the §7.2 cache hint. This is the pattern `iam-realm-provisioner` shipped for `config.idp.changed`. Audit LLD AUDIT-CALLER-1 still holds: a down or slow Audit Log never fails or slows a Catalog write, because nothing on the request path calls it. What *can* fail a write is the enqueue `INSERT` itself. That is the same database in the same transaction, so it fails only when the write itself would. An audit entry is never silently dropped while its write commits.

**Producer-side alarms** (§11.5, platform-audit's rules since v1.60): `PlatformAuditEntriesParked` fires when any row is `failed`, meaning a change is missing from the audit trail. `PlatformAuditDeliveryStalled` fires when rows stay pending too long, meaning Audit Log is unreachable or delivery is not configured (`platform_audit_delivery_enabled == 0`). A parked row is replayed with `catalog-admin-config audit-admin requeue` once the cause is fixed; its key is unchanged, so Audit Log deduplicates any replay.

### 7.7 Event architecture invariants

| # | Invariant |
|---|---|
| CAT-EVT-1 | This service publishes `DepartmentCatalogChanged` to SNS (§7.2) when `CATALOG_SNS_TOPIC_ARN` is set via `platform-events.Publisher` (`events.NewSNSPublisher` + `config.LoadSNS()`). No transactional outbox — publish is fire-and-forget; a missed notification self-heals within the 60s cache TTL. |
| CAT-EVT-2 | This service consumes **no** SQS events and therefore requires **no** `processed_events` dedup ledger and no SQS consumer process. |
| CAT-EVT-3 | `DepartmentCatalogChanged` is Glue-framed and registered in the single-producer `iam-catalog-events` registry through `platform-schemagov` (§7.4, §7.4.1). The embedded schema is `schema-gov extract`-derived from `api/asyncapi.yaml` (CI drift gate), validated before every publish, and resolved in Glue by definition once at startup. Outside dev a configured topic without `GLUE_REGISTRY_NAME` fails startup. |
| CAT-EVT-4 | Write visibility to consumers is primarily governed by cache TTL (§6). When `CATALOG_SNS_TOPIC_ARN` is set, `DepartmentCatalogChanged` provides a sub-TTL hint that allows consumers to clear their caches immediately — but this is advisory only, not a delivery guarantee. |
| CAT-EVT-5 | Any additional event type introduced here must re-enter the normal `schema-gov` pipeline and receive an HLD §9.4 catalogue entry — no ad hoc event type may bypass that governance. |

---

## 8. Key Request Flows

### 8.1 Department retirement and downstream propagation

**What retirement does to tenants that already use the department (v1.64, OP-FE-Q12).** This service touches no tenant data: retirement flips `departments.is_active` and nothing else. In tenants where the department is already active, Core's existing `tenant_departments`, `dept_memberships` and group mappings are not removed or deactivated (D-6/OP-5, non-cascading); the retirement only blocks *new* activations, memberships and mappings against it, once Core's cache has caught up (below). The operator console's confirm dialog should say exactly that, and that the delay is up to the 600 s cache TTL (24 h in the stale-if-error case). `DELETE` is `405 method_not_allowed` for every department, system or custom (CAT-3); a system department cannot be retired at all (`422 system_department_cannot_be_retired`).

An operator sets `is_active=false` on a department via CAT-2 (§8.4.2). The write commits, together with its `config.department.updated` audit entry (same transaction, delivered to Audit Log in the background, §7.6.1), and `cat:departments` is invalidated immediately (§6.1) — this service's own `GET /api/v1/departments[/:id]` reflects the retirement on the very next read. Core and Group Mapping, however, continue serving their own `om:departments`/`gm:departments` cached copies until that key's TTL expires (600 s), or — if this service is unavailable when they next miss — until the 24 h stale-if-error ceiling (§6.3). During that window, Core's D-5/TD-1 rule ("no new activation against a retired department") is being checked against a snapshot that still shows the department active, so new `tenant_departments`/`dept_memberships` rows can still be created against it (§6.4, **CAT-D7**, §16). Those rows are not automatically cleaned up once the retirement does propagate (D-6/OP-5) — an operator retiring a department for a hard business reason should plan around this window (§20.3), not treat it as instantaneous.

### 8.2 Plan catalog edit propagation

An operator PATCHes a plan tier via CAT-5 (§8.4.5) — say, raising Starter's `workflow_template_limit`. The write commits with its `config.plan.updated` audit entry (§7.6.1), `cat:plans` invalidates immediately, and this service's own `GET /api/v1/operator/plans[/:code]` reflects the change at once. Core's `om:plans` cache, however, serves the pre-edit value until its own TTL expires — an expected ~5 minute (600 s / 2) delay on average, up to a 10-minute worst case (§6.2). A tenant on that plan whose entitlements are already cached in Core's per-user `om:memberships:{tenant}:{user}` projection sees the change only at their *next* I-8 back-fill (that key's own 300 s TTL) — a second hop entirely inside Core's own cache layers, not visible to or controllable by this service. Unlike a department retirement (§8.1), a stale plan read has no lasting side effect: the next lookup after either TTL expires simply reflects the new value, with nothing left over to clean up.

### 8.3 Cache mechanism — read-through with stale-if-error fallback

The mechanism referenced by every read endpoint below (CAT-4, CAT-6, CAT-7, CAT-I1, CAT-I2) and by the two flows above:

```mermaid
flowchart TD
    A["Departments(ctx) / Plans(ctx) call"] --> B{"cat:departments\n/ cat:plans\nprimary key hit?"}
    B -- yes --> Z["return cached catalog"]
    B -- no --> C["query Postgres"]
    C --> D{"query error?"}
    D -- no --> E["populate cat:* (60s TTL)\nreturn catalog"]
    D -- yes --> F["log error"]
    F --> G["return dependency_unavailable\n(CAT-FAIL-1: cache is advisory,\nPostgres is the source of truth)"]

    subgraph consumer["Consumer side (e.g. iam-org-membership) — §6"]
        H["CatalogReader.Departments/Plans"] --> I{"om:departments\n/ om:plans hit?\n(600s TTL)"}
        I -- yes --> J["return cached catalog"]
        I -- no --> K["call CAT-I1/CAT-I2\n(GET /api/v1/internal/...)"]
        K --> L{"call succeeds?"}
        L -- yes --> M["populate om:* (600s)\n+ om:*:stale (24h)\nreturn catalog"]
        L -- no --> N{"om:*:stale hit?\n(24h TTL)"}
        N -- yes --> O["serve stale + log warning\n(CAT-D4)"]
        N -- no --> P["ErrCatalogServiceUnavailable\n— never a silent wrong answer"]
    end
```

### 8.4 API sequence diagrams (per §5.3 endpoint)

A sequence diagram per §5.3 endpoint. To avoid repetition, every request first passes the shared **Request Preamble** (§8.4.0); the per-endpoint diagrams start *after* it, at this service's handler layer, assuming the identity headers and role have already been parsed. Endpoints CAT-1–CAT-7 are reached by ordinary authenticated/operator callers through the gateway; CAT-I1/CAT-I2 are mesh-internal service-to-service calls and are drawn starting directly at the `RequireSystemRole` check instead, since they carry no end-user identity to bridge.

#### 8.4.0 Request preamble (shared by every endpoint)

```mermaid
sequenceDiagram
    autonumber
    actor Caller
    participant GW as Gateway (Envoy)
    participant MW as ProtectedMiddlewares /<br/>IdentityBridgeMiddleware
    participant RG as Route-group role gate<br/>(RequireOperatorRole /<br/>RequireSystemRole, where applicable)
    participant H as Service handler

    Caller->>GW: HTTP request
    GW->>GW: mTLS-authenticate caller, inject x-user-id / x-tenant-id / x-tenant-roles
    GW->>MW: forward request + identity headers
    MW->>MW: validate headers present and well-formed
    alt headers missing or malformed
        MW-->>Caller: 401 missing_identity_headers
    end
    MW->>MW: parse rc.Roles from x-tenant-roles
    MW->>RG: c *gin.Context
    alt route requires a role and caller lacks it
        RG-->>Caller: 403 insufficient_role
    end
    RG->>H: c *gin.Context
    Note over H: every handler re-checks its own role requirement<br/>in-handler (requireOperator/requireSystem) as defense in depth,<br/>even though RG already gated it (§10.3, §10.4)
```

#### 8.4.1 CAT-1 — `POST /api/v1/operator/departments`

```mermaid
sequenceDiagram
    participant Op as Operator caller
    participant MW as Middleware chain
    participant H as DepartmentHandler
    participant S as DepartmentService
    participant R as DepartmentRepository
    participant DB as Postgres
    participant C as Valkey

    Op->>MW: POST /api/v1/operator/departments
    MW->>MW: ProtectedMiddlewares (identity headers)
    MW->>MW: IdentityBridgeMiddleware (parse role)
    MW->>MW: RequireOperatorRole (platform_operator?)
    MW->>H: c *gin.Context
    H->>H: requireOperator(c) — defense-in-depth re-check
    H->>H: ShouldBindJSON — code/name binding required (400 validation_error)
    H->>S: Create(ctx, code, name, isSystem)
    S->>S: TrimSpace(code/name) non-blank (400 validation_error)
    S->>R: Insert(ctx, *domain.Department) — ctx carries the AuditRequest (§7.6.1)
    Note over R,DB: one withPool / RunInTx transaction
    R->>DB: INSERT INTO departments (...) VALUES (...) RETURNING ...
    DB-->>DB: uq_departments_code may reject (409 duplicate_code, D-10)
    DB-->>R: new row, or unique-violation error (rollback — no audit entry)
    R->>DB: INSERT INTO pending_audit_entries (AuditKey(...), DepartmentCreatedAudit) ON CONFLICT (id) DO NOTHING
    R->>DB: COMMIT (row + audit entry together, CAT-FAIL-3)
    R-->>S: *domain.Department, error
    S->>C: DEL cat:departments (invalidate)
    S-)S: notify DepartmentCatalogChanged (created) — best-effort SNS, §7.2
    S-->>H: *domain.Department, error
    H-->>Op: 201 + body, or mapped error status
    Note over DB: platform-audit's background Runner later delivers the entry to AL-5 (§7.6.1) — never on this request
```

#### 8.4.2 CAT-2 — `PATCH /api/v1/operator/departments/:id` (write, optimistic-locked, dual 422 outcomes)

Two representative flows — a write (CAT-2) and a cached read spanning this service and a consumer (CAT-6/CAT-I1, §8.3) — cover every mechanism the remaining endpoints reuse (optimistic locking, defense-in-depth role re-checks, read-through/stale-if-error caching). This diagram is reproduced from the shipped implementation's own `ARCHITECTURE.md`, not drafted ahead of the code, so it reflects what CI actually exercises rather than an aspirational flow. The `FOR UPDATE` pre-image, the `pending_audit_entries` enqueue and the SNS notify were added to it to match `department_repository.go`/`department_service.go` (v1.40+, §7.6.1), and the same shape applies to CAT-1 (§8.4.1, no pre-image) and CAT-5 (§8.4.5, no SNS).

```mermaid
sequenceDiagram
    participant Op as Operator caller
    participant MW as Middleware chain
    participant H as DepartmentHandler
    participant S as DepartmentService
    participant R as DepartmentRepository
    participant DB as Postgres
    participant C as Valkey

    Op->>MW: PATCH /api/v1/operator/departments/:id
    MW->>MW: ProtectedMiddlewares (identity headers)
    MW->>MW: IdentityBridgeMiddleware (parse role)
    MW->>MW: RequireOperatorRole (platform_operator?)
    MW->>H: c *gin.Context
    H->>H: requireOperator(c) — defense-in-depth re-check
    H->>H: raw-JSON check: code/is_system present? → 422 field_immutable
    H->>S: Patch(ctx, id, name, isActive, recordVersion)
    S->>S: no_mutable_field / blank name / record_version ≥ 1 checks (400)
    S->>R: Update(ctx, id, name, isActive, expectedVersion) — ctx carries the AuditRequest
    Note over R,DB: one withPool / RunInTx transaction (§9.2)
    R->>DB: SELECT ... FROM departments WHERE id=$1 FOR UPDATE (pre-image, row-locked)
    DB-->>R: before row, or none (404 department_not_found)
    R->>DB: UPDATE departments SET ... WHERE id=$1 AND record_version=$2
    DB-->>DB: touch_row bumps record_version, updated_at only if a value changed (§4.5)
    DB-->>DB: chk_system_department_active may reject (422 system_department_cannot_be_retired)
    DB-->>DB: prevent_system_department_name_change may reject (422 system_name_immutable, D-11)
    DB-->>R: updated row, or 0 rows (probe → 409 optimistic_lock_conflict)
    R->>DB: INSERT INTO pending_audit_entries (DepartmentUpdatedAudit diff) — skipped when nothing changed
    R->>DB: COMMIT (or rollback on any error above — then no audit entry)
    R-->>S: *domain.Department, error
    S->>C: DEL cat:departments (invalidate)
    S-)S: notify DepartmentCatalogChanged (renamed / retired) — best-effort SNS, §7.2
    S-->>H: *domain.Department, error
    H-->>Op: 200 + body, or mapped error status
```

#### 8.4.3 CAT-3 — `DELETE /api/v1/operator/departments/:id` (hard-blocked)

```mermaid
sequenceDiagram
    participant Op as Operator caller
    participant MW as Middleware chain
    participant H as DepartmentHandler
    Op->>MW: DELETE /api/v1/operator/departments/:id
    MW->>MW: ProtectedMiddlewares (identity headers)
    MW->>MW: IdentityBridgeMiddleware (parse role)
    MW->>MW: RequireOperatorRole (platform_operator?)
    MW->>H: c *gin.Context
    H->>H: requireOperator(c) — defense-in-depth re-check
    H-->>Op: 405 method_not_allowed (D-4 — no department is ever physically deletable)
    Note over H,Op: An unauthenticated/unauthorized caller never reaches this line —<br/>401/403 is returned by the role gate above first (corrected v1.23, §5.3)
```

#### 8.4.4 CAT-4 — `GET /api/v1/operator/plans[/:code]`

```mermaid
sequenceDiagram
    participant Op as Operator caller
    participant MW as Middleware chain
    participant H as PlanHandler
    participant S as PlanService
    participant R as PlanRepository
    participant DB as Postgres
    participant C as Valkey

    Op->>MW: GET /api/v1/operator/plans[/:code]
    MW->>MW: ProtectedMiddlewares (identity headers)
    MW->>MW: IdentityBridgeMiddleware (parse role)
    MW->>MW: RequireOperatorRole (platform_operator?)
    MW->>H: c *gin.Context
    H->>H: requireOperator(c) — defense-in-depth re-check
    H->>S: List(ctx) / GetByCode(ctx, code)
    Note over S,C: only List is cache-fronted; GetByCode skips straight to R (v1.62)
    S->>C: GET cat:plans
    alt cache hit
        C-->>S: cached catalog
    else cache miss
        S->>R: List(ctx) / Get(ctx, code)
        R->>DB: SELECT * FROM plans [WHERE code=$1]
        DB-->>R: rows, or 0 rows (404 plan_not_found for :code)
        R-->>S: []*domain.Plan / *domain.Plan
        S->>C: SET cat:plans (60s TTL)
    end
    S-->>H: plan(s)
    H-->>Op: 200 + body, or mapped error status
```

#### 8.4.5 CAT-5 — `PATCH /api/v1/operator/plans/:code`

```mermaid
sequenceDiagram
    participant Op as Operator caller
    participant MW as Middleware chain
    participant H as PlanHandler
    participant S as PlanService
    participant R as PlanRepository
    participant DB as Postgres
    participant C as Valkey

    Op->>MW: PATCH /api/v1/operator/plans/:code
    MW->>MW: ProtectedMiddlewares (identity headers)
    MW->>MW: IdentityBridgeMiddleware (parse role)
    MW->>MW: RequireOperatorRole (platform_operator?)
    MW->>H: c *gin.Context
    H->>H: requireOperator(c) — defense-in-depth re-check
    H->>H: parseLimit — double-pointer absent/null/value distinction (§5.4, CAT-D6)
    H->>S: Patch(ctx, code, *domain.PlanPatch)
    S->>S: unknown code (404 plan_not_found), no field set (400 no_mutable_field)
    S->>S: blank display_name, negative limits/trial days, audit_query_window_days below 1, negative llm/api quotas, custom_branding enum, record_version ≥ 1 (400 validation_error)
    S->>S: feature_set values scalar (400 invalid_feature_value + key)
    S->>R: Update(ctx, code, patch) — ctx carries the AuditRequest (§7.6.1)
    Note over R,DB: one withPool / RunInTx transaction (§9.2)
    R->>DB: SELECT ... FROM plans WHERE code=$1 FOR UPDATE (pre-image, row-locked)
    DB-->>R: before row, or none (404 plan_not_found)
    R->>DB: UPDATE plans SET ... WHERE code=$1 AND record_version=$2
    DB-->>DB: touch_row bumps record_version, updated_at only if a value changed (§4.5)
    DB-->>R: updated row, or 0 rows (probe → 409 optimistic_lock_conflict)
    R->>DB: INSERT INTO pending_audit_entries (PlanUpdatedAudit diff) — skipped when nothing changed
    R->>DB: COMMIT (or rollback on any error above — then no audit entry)
    R-->>S: *domain.Plan, error
    S->>C: DEL cat:plans (invalidate)
    S-)SNS: PlanCatalogChanged (on success, best-effort — §7.2)
    S-->>H: *domain.Plan, error
    H-->>Op: 200 + body, or mapped error status
```

#### 8.4.6 CAT-6 — `GET /api/v1/departments`

```mermaid
sequenceDiagram
    participant U as Authenticated caller
    participant MW as Middleware chain
    participant H as DepartmentHandler
    participant S as DepartmentService

    U->>MW: GET /api/v1/departments?active_only=
    MW->>MW: ProtectedMiddlewares (identity headers)
    MW->>MW: IdentityBridgeMiddleware (parse role — no role required beyond authenticated)
    MW->>H: c *gin.Context
    H->>S: List(ctx)
    Note over S: cat:departments read-through (§8.3) — the same cache entry CAT-I1 populates
    S-->>H: full catalog
    H->>H: apply active_only filter in-memory, after the cache read
    H-->>U: 200 + filtered body
```

#### 8.4.7 CAT-7 — `GET /api/v1/departments/:id`

```mermaid
sequenceDiagram
    participant U as Authenticated caller
    participant MW as Middleware chain
    participant H as DepartmentHandler
    participant S as DepartmentService

    U->>MW: GET /api/v1/departments/:id
    MW->>MW: ProtectedMiddlewares (identity headers)
    MW->>MW: IdentityBridgeMiddleware (parse role)
    MW->>H: c *gin.Context
    H->>H: parseUUIDParam(:id) — 400 invalid_uuid if malformed
    H->>S: List(ctx) — same cat:departments read-through as CAT-6 (§8.3)
    S-->>H: full catalog
    H->>H: find id in catalog — 404 department_not_found if absent
    H-->>U: 200 + single department body
```

#### 8.4.8 CAT-I1 — `GET /api/v1/internal/departments`

```mermaid
sequenceDiagram
    participant Core as Core Org & Membership /<br/>Group Mapping Service
    participant MW as Middleware chain
    participant H as InternalHandler
    participant S as DepartmentService

    Core->>MW: GET /api/v1/internal/departments (mTLS, mesh-internal)
    MW->>MW: ProtectedMiddlewares (identity headers)
    MW->>MW: IdentityBridgeMiddleware (parse role)
    MW->>MW: RequireSystemRole (iam-system?)
    MW->>H: c *gin.Context
    H->>H: requireSystem(c) — defense-in-depth re-check
    H->>S: List(ctx) — same cat:departments read-through as CAT-6/CAT-7 (§8.3)
    S-->>H: full catalog
    H-->>Core: 200 { departments[], as_of }
```

#### 8.4.9 CAT-I2 — `GET /api/v1/internal/plans`

```mermaid
sequenceDiagram
    participant Core as Core Org & Membership /<br/>Audit Log Service
    participant MW as Middleware chain
    participant H as InternalHandler
    participant S as PlanService

    Core->>MW: GET /api/v1/internal/plans (mTLS, mesh-internal)
    MW->>MW: ProtectedMiddlewares (identity headers)
    MW->>MW: IdentityBridgeMiddleware (parse role)
    MW->>MW: RequireSystemRole (iam-system?)
    MW->>H: c *gin.Context
    H->>H: requireSystem(c) — defense-in-depth re-check
    H->>S: List(ctx) — same cat:plans read-through as CAT-4 (§8.3)
    S-->>H: full catalog + per-item record_version
    H-->>Core: 200 { plans[], record_versions{} }
```

---

## 9. Concurrency, Consistency, and Failure Handling

### 9.1 Optimistic concurrency

CAT-2 and CAT-5 use the monotonic **`record_version`** column (§4.2, bumped by each table's `touch_row` trigger, §4.5) as the version token — not `updated_at`, for the same reason every optimistic-lock design on this platform avoids timestamp equality under sub-millisecond concurrent writes. Both PATCH bodies carry `record_version` (the value the client last read); the write executes `UPDATE ... SET ... WHERE id/code=$1 AND record_version=$2` (§8.4.2, §8.4.5). Zero rows affected means either the row doesn't exist or a concurrent writer already won — the repository probes which case applies and the handler returns `404`/`409 optimistic_lock_conflict` accordingly. The `409` body carries the row's actual current `record_version` (§17) so a client can retry without a second round-trip. Given how rare writes are on this service (§2 — "writes happen only on operator action"), a sustained nonzero conflict rate is itself diagnostic of a caller retry-storm or a tooling bug rather than expected contention (§11.2's `iam_catalog_admin_optimistic_lock_conflicts_total` metric and its alert exist for exactly this). Since v1.40 the update paths also take a `SELECT … FOR UPDATE` row lock on the pre-image before the version-checked `UPDATE` (§7.6.1), so two concurrent PATCHes of the same row serialize on that lock and the loser still gets `409`; the lock never spans more than that one short repository transaction.

### 9.2 Transaction discipline

`pgcommon.RunInTx` wraps every repository call in its own transaction (`withPool`, `internal/adapter/outbound/postgres/db.go`, §3.3.2). There is no `TxRunner` seam: each write changes a single business row, and since v1.40 the CAT-1/CAT-2/CAT-5 transaction also holds a `FOR UPDATE` pre-image read (updates only) and the `pending_audit_entries` insert (§7.6.1). All of it happens inside that one repository call, so the business row and its audit entry commit or roll back together (**CAT-FAIL-3**, below). Repository and service code matches Postgres errors structurally via `pgcommon.IsUniqueViolation`/`IsCheckViolation`/`ConstraintName` rather than message substring matching (§3.3.2).

### 9.3 Dependency failure matrix

| Scenario | Detection | Effect on this service | Effect on callers |
|---|---|---|---|
| Catalog Service DB down | Health check / `/readyz` fails | Service marks itself not-ready; writes rejected `503` | Core/Group Mapping serve from cache (TTL, then stale-if-error fallback, §6); no impact to I-8 |
| Catalog Service fully down (pod-level) | Envoy circuit-breaker / connection refused | n/a (service unavailable) | Same as above — cache/stale-if-error absorbs it; a write to CAT-1/2/5 fails `503` until recovery, which only blocks operator actions |
| `CAT-I1`/`CAT-I2` internal call times out | Caller-side timeout (50 ms budget) | No effect on this service | Caller falls through to its stale-if-error key; if that's also empty (never-yet-populated cache, e.g. a brand-new Core replica on first boot), the caller's admin/JIT write path returns `503 catalog_unavailable` — never a silent wrong answer |
| Optimistic-lock conflict on CAT-2/CAT-5 | `record_version` mismatch | `409 optimistic_lock_conflict`, unchanged from O&M's existing behaviour | Caller re-fetches and retries |
| A CAT-1/CAT-2 write succeeds but the local `cat:departments`/`cat:plans` cache `DEL` fails | WARN log (`… cache invalidation failed`), post-commit; retried once 2 s later (§6.1) | Self-heals within 60 s TTL | None — same posture as every cache in this stack (CACHE-3 equivalent) |
| SNS slow or down during a CAT-1/CAT-2 write | WARN log (`DepartmentCatalogChanged publish failed`); `platform_messages_published_total{outcome="error"}` | The write still succeeds; the publish is capped at 3 s (§7.2) | Consumers refresh on their TTL instead of on the event |
| A request runs past the 30 s deadline | `platform_http_request_timeouts_total` | gincommon's timeout middleware answers `503`; `HandleError` leaves the expired deadline to it (a client disconnect is recorded as 499) | Caller retries |
| Audit Log unreachable or returning `429`/`5xx` | Delivery retried; `platform_audit_deliveries_total{outcome="error"}` | None on writes: delivery is background-only (§7.6.1). Entries stay pending with backoff; `PlatformAuditDeliveryStalled` | None |
| Audit Log permanently rejects an entry (non-retryable `4xx`) | `platform_audit_deliveries_total{outcome="failure"}`; row parked `failed` | That one change is missing from the audit trail until replayed; `PlatformAuditEntriesParked` | None |

### 9.4 Failure invariants

| # | Invariant |
|---|---|
| CAT-FAIL-1 | This service's own cache (`cat:*`) is advisory; its own Postgres database is the source of truth. A cache miss or Valkey outage falls through to Postgres, never to a wrong answer. |
| CAT-FAIL-2 | A Catalog Service outage **never** produces an incorrect authorization or entitlement decision downstream — at worst it produces a **stale** one (bounded by TTL, then by the 24 h stale-if-error ceiling), because every consumer treats this service's data as a cached snapshot, never a live dependency of the request path it protects. |
| CAT-FAIL-3 | Writes are all-or-nothing (`RunInTx`): each changes one business row and, since v1.40, enqueues its audit entry in the same transaction (§7.6.1). A committed write therefore always has its audit entry, and a rolled-back one never does; there is no partial-write failure mode beyond standard Postgres transaction semantics. |
| CAT-FAIL-4 | This service has no transactional *event* outbox and no SQS consumer (§7); `DepartmentCatalogChanged` is fire-and-forget. The one durable-delivery path is `pending_audit_entries` → AL-5 (§7.6.1). A crash mid-delivery re-delivers the row once its claim lease lapses (batch × `AUDIT_LOG_TIMEOUT` + 30 s, v1.42), and the stable idempotency key makes that harmless. |

---

## 10. Security

### 10.1 Tenant isolation — none required

**Global tables, no RLS.** Neither `departments` nor `plans` carries a `tenant_id`; there is no row-level security policy on either, matching their treatment in the O&M LLD today (§4.3's "Tables without RLS" list already named both) and restated at §4.3. `pending_audit_entries` (v1.40) has no RLS either: every entry is platform-owned, and its `tenant_id` column (since v1.58) always holds the platform-scope tenant sentinel, `audit.PlatformTenantID`, written at enqueue (§4.2, §7.6.1, §10.6).

### 10.2 App role and CI enforcement

**`org_membership_app`-equivalent role.** This service's DB role (`catalog_admin_app`) has no `BYPASSRLS` grant (there is nothing to bypass), and CI verifies this directly — `TestRoles_AppRoleHasNoBYPASSRLS` (`test/e2e/roles_test.go`), mirroring O&M's own `TestRLS_Case1b_AppRoleHasNoBYPASSRLS`, queries `pg_roles.rolbypassrls` against a real Postgres and fails the build if it's ever true. This assertion previously existed only as a claim in this document, with no actual test or CI job behind it — added when a reconciliation pass found the gap.

### 10.3 Write authorization

**Write authorization is a service-layer role check, not a DB mechanism.** Every write endpoint (CAT-1, CAT-2, CAT-5) re-checks `rc.Roles` for `platform_operator` in the handler, and both operator gates refuse the `iam-system` service identity (`x-user-id: iam-system`, which `IdentityBridgeMiddleware` maps to the nil UUID) with `403 insufficient_role` — it is for the CAT-I1/CAT-I2 reads only, and a write under it would leave an audit entry with no attributable actor (v1.54). The handler check exactly mirrors OP-1/OP-6/OP-7's existing enforcement pattern (§5.2, §8.4). The DB grants `SELECT` broadly (mesh-readable) and restricts `INSERT`/`UPDATE` to the same single `catalog_admin_app` role used for both migrations and app traffic — deliberately not split into a separate migrator/app-role pair (`000001_init_schema.up.sql`'s own comment: "no migrator/admin_readonly split is needed — no cross-tenant data exists to read around"). No role is granted `DELETE` on `departments` or `plans`; hard-delete is triggered to fail regardless (OP-3/D-4, §4.5), and the grant is withheld too, in defense in depth. The one `DELETE` grant is `catalog_admin_app`'s on `pending_audit_entries` (`000001_init_schema`), because the drainer removes each delivered row (§4.2).

### 10.4 Internal routes are mesh-only

**Internal routes (`CAT-I1`, `CAT-I2`) are mesh-only.** Served at `GET /api/v1/internal/departments`/`GET /api/v1/internal/plans` — the same `/api/v1` prefix as every other route in this service, not a separate `/internal/*` URL namespace (corrected in v1.2, **CAT-D8**, §16). The mesh-only boundary is enforced by the `RequireSystemRole` middleware (`iam-system` role check) plus the mesh's NetworkPolicy (IAPI-1) — mTLS-authenticated, no external ingress, no JWT parsing, no tenant context (there is none to check) — not by the path shape. The chart's ingress rule for service-to-service traffic (`deploy/helm/templates/networkpolicy.yaml`) admits only the pods named in `networkPolicy.internalCallers` (by `app.kubernetes.io/name`: `iam-org-membership`, `group-mapping`, `iam-audit-log`, `iam-delegation` (CAT-7, v1.55) by default, each optionally in another namespace) on the API port, besides the gateway namespace. Roles arrive as gateway-injected headers this service trusts, so the previous namespace-wide rule (`podSelector: {}`, before v1.54) let any pod in the namespace act as `platform_operator`; a new CAT-I1/CAT-I2 consumer must now be added to that list.

### 10.5 Personal data

Neither catalog table has ever held personal data. Since v1.40 the one personal data this service handles is the acting operator's user ID, client IP and `User-Agent` inside undelivered `pending_audit_entries` rows (platform staff, never tenant data subjects); see §15.1 for the full statement and §15.4 for retention.

### 10.6 Outbound AL-5 edge (v1.40)

The AL-5 call made by `platform-audit`'s outbox `Runner` and client (v1.58, §7.6.1) is this service's only outbound call to another IAM service, and it is never made on a request path.

- **Identity.** It authenticates as the reserved `iam-system` principal (the library's IAM caller defaults): `x-user-id: 00000000-0000-0000-0000-0000000000a1` (`audit.IAMSystemActorID`), `x-tenant-roles: iam-system`, `x-tenant-id: 00000000-0000-0000-0000-0000000000b1` (`audit.PlatformTenantID`, the entry's own `tenant_id`), plus `Idempotency-Key` (`domain.AuditKey`). There is no credential to rotate; peer authentication is the mesh's mTLS, as for every internal call.
- **Network.** Egress to Audit Log is opened only when `env.AUDIT_LOG_BASE_URL` is set (`networkPolicy.auditLogEgress`, default port `8080`). Audit Log is deployed in the same namespace as this service, so the rule carries no `namespaceSelector` by default: it matches this release's own namespace only, whatever that namespace is named (v1.44). Its `podSelector` is empty (any pod in that namespace on that port) until Audit Log's chart publishes its pod labels. Setting `auditLogEgress.namespaceSelector` is only for a future cross-namespace deployment.
- **Operator identity in entries.** The actor recorded in each entry comes from the gateway-injected `x-user-id`, which `IdentityBridgeMiddleware` parses and attaches (with `ClientIP`, `User-Agent` and the trace ID) as a `domain.AuditRequest` via `port.WithAuditRequest`. A request whose `x-user-id` is the literal `iam-system`, or a repository call with no request context, is recorded as the `iam_system` actor.
- **Configuration guards.** There is no tenant variable to misconfigure: every entry's `tenant_id` is `audit.PlatformTenantID`, written at enqueue (v1.58). `validateRequiredEnv` refuses to start outside dev without `AUDIT_LOG_BASE_URL`, and with any malformed `AUDIT_*` value or an `AUDIT_SOURCE_SERVICE` other than `iam-catalog-admin` (`loadAuditConfig`).

---

## 11. Observability

### 11.1 SLOs

| SLO | Target | Source |
|---|---|---|
| `GET /api/v1/departments[/:id]` (CAT-6/CAT-7), cache hit | 15 ms p99 | New — proposed for this LLD, mirroring the source LLD's own cache-hit/cache-miss SLO split for a comparably simple read (`org_membership_lld_5.md` §11.1) |
| `GET /api/v1/departments[/:id]` (CAT-6/CAT-7), cache miss | 40 ms p99 | New |
| `GET /api/v1/internal/departments` (CAT-I1) | ≤30 ms p99 | Already stated in §5.4 |
| `GET /api/v1/internal/plans` (CAT-I2) | ≤30 ms p99 | Already stated in §5.4 |
| `POST /api/v1/operator/departments` (CAT-1) / `PATCH .../:id` (CAT-2) | 100 ms p99 | New — one business row plus, since v1.40, its same-transaction `pending_audit_entries` insert (and, for CAT-2, a `FOR UPDATE` pre-image read); still no downstream synchronous call (§3's request-path leaf property — AL-5 delivery is background-only, §7.6.1) |
| `GET`/`PATCH /api/v1/operator/plans[/:code]` (CAT-4/CAT-5) | 100 ms p99 | New (CAT-5 carries the same pre-image lock and audit insert as CAT-2) |
| Availability | 99.9% monthly | Platform-wide default, reused by every sibling LLD including `iam-lld-realm-provisioner-v1_1.md` |

None of these figures existed in the source LLD for the operator-facing endpoints — O-1/O-2/O-5/O-6 carried no SLO row there either. They are this document's own proposal, sized by analogy to the source LLD's simplest single-row read/write SLOs, and are tracked as an open confirmation item (**CAT-Q5**, §16) rather than presented as already agreed.

### 11.2 Metrics

Prometheus scrape of this service's `/metrics` (platform-wide convention). **Naming:** the business metrics' primary names carry the `iam_catalog_admin_*` prefix (Enterprise Platform Observability Standard, `<domain>_<service>_<metric>`); every one carries the `{domain, service, environment}` const labels. The pre-standard `catalog_admin_*` twins were removed with no compatibility period (never deployed to dev or production), matching the platform libraries' own removal of their legacy names; no shipped alert, rule or dashboard used them.

- `iam_catalog_admin_requests_total{route, status}` — every CAT-1 through CAT-I2 call's terminal outcome.
- `iam_catalog_admin_request_duration_seconds{route}` — a **Histogram** with buckets landing exactly on this section's own SLO thresholds (5/10/15/20/30/40/50/75/100/250/500/1000/2500 ms), not a Summary (reversed from the original design at v1.6, **CAT-D13**, §16): a Summary's client-side quantiles cannot answer "what fraction of requests were under 40 ms" or be aggregated with `histogram_quantile()` across routes, which `deploy/monitoring/slo-rules.yml`'s multi-window burn-rate alerts need. Feeds the SLOs above and that file directly.
- `iam_catalog_admin_writes_total{table, op}` — `departments`/`plans` inserts and updates, split by table (CAT-1/CAT-2 vs. CAT-5).
- `iam_catalog_admin_cache_hits_total{key}` / `iam_catalog_admin_cache_misses_total{key}` — this service's own `cat:departments`/`cat:plans` local cache (§6), **not** a substitute for the consumer-side visibility noted below. Shipped as two counters rather than a single ratio gauge: a hit ratio is a one-line PromQL derivation from two counters already exposed (`sum(rate(iam_catalog_admin_cache_hits_total[5m])) / (sum(rate(iam_catalog_admin_cache_hits_total[5m])) + sum(rate(iam_catalog_admin_cache_misses_total[5m])))`), and instrumenting a third, redundant gauge alongside them would just be another series to keep in sync with the two that already carry the same information — this document previously named only a `catalog_admin_cache_hit_ratio{key}` gauge and was never reconciled to this shipped design.
- `iam_catalog_admin_optimistic_lock_conflicts_total{table}` — CAT-2/CAT-5's `409 optimistic_lock_conflict` rate; a sustained nonzero rate is itself diagnostic of a caller retry-storm or a tooling bug, not expected in steady state given how rare writes are (§2, §9.1).
- `platform_audit_*` — `platform-audit`'s own metrics (`audit.InitMetrics`, same identity and registerer, v1.58): deliveries by outcome, pending entries and oldest pending age, invalid entries skipped at enqueue, runner up/last tick, delivery enabled, with the library's rules and dashboard. They are the only audit-delivery metrics: the service's own `iam_catalog_admin_audit_delivery_total`, `…_audit_delivery_enabled` and `…_pending_audit_entries` were retired in v1.60 (release N+1).
- Tier 1 HTTP request metrics (`platform_http_*`, `platform_build_info{version}`) from the shared Gin middleware, identical shape to every sibling service.
- `platform_dependency_request_seconds{dependency, operation, outcome}` — the registry's shared histogram, owned by platform-events (SNS publish, codec encode); `platform-audit`'s client records AL-5 deliveries on it as `dependency="auditlog"`, `operation="write_entry"`, `outcome` `success`/`failure`/`error` (v1.55). SNS publish outcomes are platform-events' `platform_messages_published_total{topic, event_type, outcome}` (v1.55 removed the duplicate `iam_catalog_admin_event_publish_total`).
- `platform_db_*` pool/query/retry instruments from `pgmetrics.InitWithIdentity` (called before `pgcommon.NewPool`, which then registers the `platform_db_pool_connections{state}`/`platform_db_pool_max_connections` gauges) and platform-events' `platform_*` metrics from `events.InitMetrics`, registered onto the same `gincommon.MetricsRegisterer()` as HTTP and `iam_catalog_admin_*` collectors.

**Consumer-side metrics this service does not itself emit, but depends on for full observability:** `om:departments`/`om:plans`/`gm:departments` cache-miss rate and stale-if-error activation count are emitted by Core and Group Mapping Service, not by this service (§11.4 combines both) — flagged explicitly here so a reader does not look for these metrics on this service's own `/metrics` endpoint and conclude they are missing.

### 11.3 Tracing and logging

`gincommon.InitTracingWithConfig` installs the TracerProvider unconditionally, with the same service/version/domain/environment identity as the metrics (in-process spans get valid trace IDs even without a collector; OTLP export is a no-op until `OTEL_EXPORTER_OTLP_ENDPOINT` is set), matching `iam-org-membership`/`iam-realm-provisioner`. `pgcommon.Config.Tracer` (`gincommon.NewSpanTracer`) adds a `db.query` span per query on that same provider. A request trace through this service typically shows `inbound.http → core.service.<use_case> → outbound.postgres → outbound.valkey (cat:* read/DEL)`, with no `outbound.*` call to any other IAM service on the request path (§3's request-path leaf property; the CAT-1/CAT-2 SNS publish is the one AWS call). AL-5 deliveries are traced separately: `platform-audit`'s AL-5 client's `otelhttp` transport records one HTTP client span per delivery, and because the Runner runs on a background context outside any request, each is its own root span. The originating request's `trace_id` is not lost: it travels inside the audit entry body (`AuditEntry.TraceID`, §7.6.1). Structured JSON logs (Zap via `platform-gincommon/v2/pkg/logger`, scraped to Loki) carry `trace_id`, `request_id`, and the `platform_operator` principal's `sub` for every CAT-1/CAT-2/CAT-5 write; since v1.40 the durable record of that write is the AL-5 entry (§7.6.1), and the logs are supplementary. `newAuditOutbox` logs a startup `platform-audit outbox wired` (with `claim_lease`) line, plus `audit-entry delivery disabled` when `AUDIT_LOG_BASE_URL` is unset; the Runner logs a WARN per failed delivery attempt. **Every request log line, not just writes, also carries a `tenant_id`** — `IdentityBridgeMiddleware` requires a valid `x-tenant-id` header (401s if it's absent or malformed) and `platform-gincommon`'s shared logging middleware then logs that header, unredacted, as `tenant_id` on every request — even though this service never reads the parsed value for anything afterward (verified: no `.TenantID` reference exists outside the one parse site). See **CAT-D12** (§16) for why the header stays required despite being unused.

### 11.4 Dashboards

A "Catalog / Admin Config" Grafana folder alongside the platform's existing "IAM" folder:

- **Requests & Writes**: request rate/latency for CAT-1 through CAT-I2 by route, `cat:departments`/`cat:plans` cache hit ratio, optimistic-lock-conflict rate. Shipped as `deploy/monitoring/dashboards/catalog-admin-requests-writes.json` (v1.19) — the only one of these three dashboards this repository builds; see that directory's `README.md` for why the other two don't belong here. **Known gap (v1.40+):** the board has **no audit-delivery panels**. `iam_catalog_admin_audit_delivery_total`, `iam_catalog_admin_pending_audit_entries` and `iam_catalog_admin_audit_delivery_enabled` (§11.2) are observable only through ad-hoc PromQL and the two §11.5 alerts until panels are added.
- **Consumer Health** (cross-service panel, sourced from Core's and Group Mapping's own metrics, not this service's): `om:departments`/`om:plans`/`gm:departments` cache-miss rate and stale-if-error fallback activation count — the signal that this service is degraded from a consumer's perspective even when every panel above looks healthy (the asymmetry noted in §11.2).
- **Migration Soak** (Wave-1 only) — retired. The Contract step in §19 has completed (verified against Core's shipped code); the `410 Gone` retirement routes this panel would have watched no longer exist in Core at all (removed, not just disabled), so there is nothing left for this panel to show. Left here only as a historical note for whoever eventually removes the empty Grafana folder entry.

### 11.5 Alerts

| Condition | Severity | Shipped as |
|---|---|---|
| This service's `/readyz` failing for > 5 minutes | SEV-2 (operator writes blocked) | `IAMCatalogAdminDown` (`deploy/monitoring/app-alerts.yml`/`prometheusrule.yaml`) — scrape-absence (`absent(up==1)` for 2m), not a literal `/readyz`-response check. This is the same proxy every sibling service in this platform uses (checked `iam-group-mapping`'s own alert set) — none of them alert on `/readyz` via a distinct mechanism (e.g. a blackbox exporter probe); a pod failing readiness is removed from the Service's endpoints and, if sustained, stops being scraped as `up`, which this alert catches. `severity: critical` is this platform's label for SEV-2. |
| Any consumer's stale-if-error fallback activating | SEV-3 (early warning that a consumer's cache is aging past its normal TTL and this service isn't answering, §6) | Not this service's own alert — emitted by Core's/Group Mapping's own monitoring, since the fallback activates in *their* code (§11.4). |
| `410 Gone` traffic on the pre-drop retirement routes during the Wave-1 soak period | SEV-3 (signals a caller that missed the cutover, §19) | Moot — the Wave-1 migration (§19) has completed and the retirement routes this alert would watch were removed from Core entirely in the Contract step, not merely retired-and-kept. This condition was never this service's own alert to ship in the first place (the routes it watches live in Core), and now there is nothing left to watch it for. |
| Optimistic-lock-conflict rate on CAT-2/CAT-5 sustained > 0 for > 15 minutes | SEV-3 (retry storm or tooling bug — writes are rare enough that any sustained rate is unexpected) | `IAMCatalogAdminOptimisticLockConflicts` — matches exactly (15m, `sum(rate(...)) by (table) > 0`, `severity: warning` = this platform's SEV-3 label). |
| Any `pending_audit_entries` row parked `failed`, or rows pending too long (Audit Log unreachable, not admitted, or delivery not configured) | per platform-audit's rules (a CAT-1/2/5 change missing from the audit trail, §7.6.1) | platform-audit's `PlatformAuditEntriesParked`, `PlatformAuditDeliveryStalled` and siblings, vendored as `deploy/helm/files/platform-audit.rules.yml` (raw twin `deploy/monitoring/platform-audit-rules.yml`); this service's own `IAMCatalogAdminAudit*` pair was retired in v1.60. Runbook §20.6. |
| CAT-I1/CAT-I2 error rate > 10% over 5 minutes | SEV-2 (every consumer's cache-population path is degraded simultaneously) | `IAMCatalogAdminInternalErrorRate` — matches exactly (`iam_catalog_admin_requests_total{route=~"/api/v1/internal/.*"}` in both `app-alerts.yml` and the Helm `prometheusrule.yaml`; 10%, 5m, `severity: critical`). |
| Multi-window error-budget burn on any of §11.1's three route-class latency SLOs | SEV-2 (fast burn, 5m+1h, 14.4× budget) / SEV-3 (slow burn, 1h, 6× budget) | `IAMCatalogAdminSLO{1,2,3}{PublicRead,Internal,Operator}Latency{FastBurn,SlowBurn}` (`deploy/monitoring/slo-rules.yml`) — a proper error-budget burn-rate SLO, distinct from the threshold-only `HighLatency`/`CriticalLatency` alerts below; needs `iam_catalog_admin_request_duration_seconds` to be a Histogram (**CAT-D13**, §16), which is why this alert set could not exist before that reversal. |

This platform's shipped alert labels use `severity: critical`/`severity: warning`, not this document's `SEV-2`/`SEV-3` — the "Shipped as" column states the mapping explicitly (`critical` = SEV-2, `warning` = SEV-3) rather than leaving a reader to infer it. Several more alerts exist in `deploy/monitoring/app-alerts.yml` but are not this table's concern, since none of them map to a condition this section documents — they're the platform-wide conventions every sibling service ships, layered underneath (or alongside) the alerts above, not a substitute for them: the generic, all-route `IAMCatalogAdminHighErrorRate`/`CriticalErrorRate` (5%/20% on `platform_http_requests_total`, per `domain, service, environment`), `IAMCatalogAdminHighLatency`/`CriticalLatency` (p99 over 250 ms/1 s on `platform_http_request_duration_seconds`), and `IAMCatalogAdminReplicasMissing` (fewer than 2 pods reporting `up` for 5 minutes — an early warning ahead of `IAMCatalogAdminDown`'s full-outage scrape-absence check above). `deploy/monitoring/slo-rules.yml` is a separate, standalone rule file (not part of `prometheusrule.yaml`/`app-alerts.yml`), mirroring `iam-org-membership`'s own `slo-rules.yml` pattern (multi-window multi-burn-rate, SRE book Ch. 5) rather than folding burn-rate recording rules into the simpler threshold-alert files above.

### 11.6 Runbooks

Every alert in `app-alerts.yml`, `slo-rules.yml`, `schema-registry-alerts.yml` and the Helm `PrometheusRule` carries a `runbook` annotation pointing at its entry in `docs/observability/runbooks.md` (v1.54; checked in CI by `.github/scripts/check-alert-runbooks.py`). That directory also documents this service's Observability Standard implementation (identity, metric tiers, CI checks), the generated metric inventory and the renamed metric names. Pointers only here: forcing a consumer cache refresh ahead of its TTL and rotating the Postgres/Valkey connection-string secrets are in §20 (Operational Considerations); replaying `failed` audit entries (`IAMCatalogAdminAuditEntriesRejected`) and recovering from delivery being disabled or stalled (`IAMCatalogAdminAuditDeliveryStalled`) are in §20.6; the now-closed `410 Gone` migration-soak-recovery and pre-Contract rollback procedures are recorded as historical notes in §19 (Migration Strategy).

---

## 12. Configuration

Operational thresholds are externalized configuration, not compiled constants, matching the source LLD's own config-not-code philosophy (e.g. `plans.trial_duration_days`, `org_membership_lld_5.md` §16 A32(g)):

```yaml
# values-prod.yaml (excerpt)
catalogAdminConfig:
  cache:
    catalogTtlSeconds: 60        # cat:departments / cat:plans (§6)
  migration:
    wave1SoakMinReleases: 1       # minimum releases the 410 Gone soak runs before the Contract step (§19 step 3) — see CAT-Q2, §16
  featureFlags:
    webhookInvalidation: false    # CAT-D3/CAT-D7 — TTL-only at ship time; flip only if the deferred push-based option is built
db:
  pool:
    maxConns: 10                  # sized for a read-heavy, write-rare workload (§2) — no per-tenant connection multiplexing to reason about, unlike every RLS-scoped sibling service
replicas: 2                       # §13.1
```

**Environment variables (complete list):**

| Variable | Required | Default | Description |
|----------|----------|---------|-------------|
| `DATABASE_URL` | Yes (or PG_* vars) | — | RDS Postgres app DSN |
| `MIGRATION_DATABASE_URL` | When `PG_BOUNCER_MODE=true` | — | Direct DSN bypassing PgBouncer for migrations |
| `VALKEY_URL` | Yes | — | `rediss://` Valkey connection string |
| `CATALOG_TTL_SECONDS` | No | `60` | TTL for `cat:departments` and `cat:plans` cache keys |
| `APP_ENV` | No | `dev` | `local`/`dev`/`test`/`staging`/`prod` only (the platform libraries reject anything else); the `environment` label |
| `APP_NAME` | No | `iam-catalog-admin` | `service` metric label and trace `service.name`; must stay `iam-catalog-admin` (Tier 3 prefix) |
| `OBSERVABILITY_DOMAIN` | No | `iam` | `domain` metric label, trace `service.namespace` |
| `APP_PORT` / `METRICS_PORT` | No | `8081` / `9090` | API and `/metrics` listeners |
| `BUILD_VERSION` | No | ldflags value | `platform_build_info{version}`, trace `service.version` (Helm sets it from the image tag) |
| `DOCS_ENABLED` / `DOCS_AUTH_TOKEN` | No | `false` / — | Swagger UI; outside dev gated by the bearer token (an optional Helm secret) |
| `PG_HOST`/`PG_PORT`/`PG_USER`/`PG_PASSWORD`/`PG_DBNAME`/`PG_SSLMODE` | When `DATABASE_URL` is unset | `localhost`/`5432`/—/—/—/`require` | DSN parts (local dev); Helm uses `DATABASE_URL`, whose `sslmode` must be `require` or stronger |
| `PG_MAX_CONNS` / `PG_MIN_CONNS` | No | `10` / `2` (`0` with `PG_BOUNCER_MODE=true`) | Pool sizing |
| `PG_BOUNCER_MODE` | No | `false` (Helm `true`) | PgBouncer transaction pooling (simple protocol) |
| `PG_STATEMENT_TIMEOUT` / `PG_LOCK_TIMEOUT` | No | server setting (Helm `5s` / `2s`) | Applied by pgcommon with `SET LOCAL` per transaction; not to migrations |
| `PG_SLOW_QUERY_THRESHOLD` | No | `200ms` | Slow-query WARN log and `platform_db_slow_queries_total` |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | No | `localhost:4317` (Helm: the collector) | OTLP gRPC trace export; `OTEL_TRACES_EXPORTER=none` turns it off |
| `OTEL_EXPORTER_OTLP_INSECURE` / `OTEL_TRACES_SAMPLER_RATIO` / `OTEL_PROPAGATOR_BAGGAGE` / `OTEL_TRACES_IGNORE_REMOTE_PARENT_SAMPLED` | No | dev/local `true`/`1.0`, else `false`/`0.1`; `false`; `false` | platform-gincommon tracing options |
| `LOG_LEVEL` / `LOG_SAMPLING` | No | `debug` in dev/local, else `info` / `false` | platform-gincommon logger |
| `SHUTDOWN_DELAY` | No | `5s` | Keep serving this long after SIGTERM before draining, so the endpoint removal propagates first (§13.1); plus the 30 s API drain, the 10–15 s audit Runner stop (in parallel with the 10 s metrics drain) and the 5 s flush it must fit `terminationGracePeriodSeconds` (55) |
| `GOMEMLIMIT` | No | unset (Helm `230MiB`) | Go GC soft memory limit, ~90% of `resources.limits.memory` (§13.1) |
| `CATALOG_SNS_TOPIC_ARN` | No | — | ARN of the `iam-catalog-events` SNS topic. When set, `SNSEventNotifier` is wired and `DepartmentCatalogChanged` is published after every CAT-1/CAT-2 write and `PlanCatalogChanged` after every CAT-5 write. When unset, `NoopEventNotifier` is used — no SNS calls, no external dependency (§7.2) |
| `GLUE_REGISTRY_NAME` | With `CATALOG_SNS_TOPIC_ARN`, outside dev | — | Glue Schema Registry (`iam-catalog-events`) the `DepartmentCatalogChanged` version is resolved from, by definition, at startup (§7.4.1). Unset in dev = plain JSON (still validated). Set but not registered/`AVAILABLE` = startup fails. |
| `AWS_REGION` / `AWS_ENDPOINT_URL` | With `CATALOG_SNS_TOPIC_ARN` | — / — | Region for SNS + Glue; endpoint override for floci (`http://localhost:4568`). |
| `AUDIT_LOG_BASE_URL` | Outside dev | — (Helm: `http://iam-audit-log.iam.svc.cluster.local:8080`) | Audit Log's internal API base URL (§7.6.1; Audit LLD §12/§18.2, AL-Q17, rev 0.17); `platform-audit`'s client appends `/api/v1/internal/audit-entries`. Required outside dev (`validateRequiredEnv`); the chart sets it, so delivery is on by default in-cluster. Unset in dev = delivery off: the Runner starts without a client (one startup WARN), `iam_catalog_admin_audit_delivery_enabled` is `0`, the backlog gauges are still reported, and entries accumulate in `pending_audit_entries` until it is set. In Helm, setting it also opens the NetworkPolicy egress to Audit Log (`networkPolicy.auditLogEgress`, §10.6). |
| `AUDIT_SOURCE_SERVICE` | No | `iam-catalog-admin` | `source_service` on every entry; must equal `iam-catalog-admin` or startup fails (`loadAuditConfig`). There is no tenant variable: entries carry Audit Log's platform tenant (`audit.PlatformTenantID`, `00000000-0000-0000-0000-0000000000b1`), written at enqueue (v1.58 removed `AUDIT_PLATFORM_TENANT_ID`). |
| `AUDIT_DELIVERY_INTERVAL` | No | `5s` | Runner tick, 1s–1m. |
| `AUDIT_DELIVERY_BATCH_SIZE` | No | `50` | Rows claimed per tick. |
| `AUDIT_LOG_TIMEOUT` | No | `5s` | Per-request AL-5 timeout, 1s–25s. Also sizes the shutdown stop (`auditStopTimeoutFor`: + 5 s, clamped to 10–15 s, §13.1). |
| `AUDIT_DELIVERY_CLAIM_LEASE` | No | max(1m, timeout + 35s) | How long a claimed row is held before another replica may re-claim it (at least `AUDIT_LOG_TIMEOUT` + 35 s, at most 15m); logged at startup as `claim_lease`. |
| `AUDIT_DELIVERY_BACKOFF_MAX` / `AUDIT_DELIVERY_MAX_ATTEMPTS` | No | `5m` / `50` | Retry backoff cap (10s–30m); retry budget (5–500) before a row is parked `failed` (`skew` and `not_admitted` waits never park). |
| `AUDIT_DISPOSED_RETENTION` | No | `2160h` (90 days) | How long a row disposed with `audit-admin discard`/`resolve` is kept before the Runner's purge (every `AUDIT_PURGE_INTERVAL`, 1h) removes it (§15.4). |

Every `AUDIT_*` variable is read by `platform-audit`'s `config.FromLookup` (`loadAuditConfig`); a malformed or out-of-range value fails startup — `validateRequiredEnv` runs `loadAuditConfig` before connecting, so it is reported with the other env errors. The library's remaining `AUDIT_*` knobs keep its defaults.
| `APP_PORT` | No | `8081` | API server port |
| `METRICS_PORT` | No | `9090` | Prometheus `/metrics` port (separate from API port) |
| `APP_ENV` | No | `dev` | Environment name — controls SSL enforcement, Gin release mode |

Secrets: `DATABASE_URL`/`MIGRATION_DATABASE_URL` (RDS Postgres connection strings) and `VALKEY_URL` (Valkey connection string), secret-managed via External Secrets Operator in staging/production, plus the optional `DOCS_AUTH_TOKEN` (Helm `optionalEnvFromSecret`). `CATALOG_SNS_TOPIC_ARN`, `GLUE_REGISTRY_NAME` and the `AUDIT_*` values are plain (non-secret) Helm `env` entries; the NetworkPolicy opens AWS egress only when `CATALOG_SNS_TOPIC_ARN` is set. This service has no Keycloak Admin API or external IdP credential to rotate, and no AL-5 credential either (the call is authenticated by mesh mTLS and the `iam-system` headers, §10.6). Configuration is validated at startup, failing fast on missing or misconfigured required values.

Of the four example keys above, only `catalogTtlSeconds` and `db.pool.maxConns` have shipped code/Helm representation (`CATALOG_TTL_SECONDS`/`PG_MAX_CONNS`, `main.go`). The other two are correctly absent, not overlooked:

- **`migration.wave1SoakMinReleases`** configured a step (§19's `410 Gone` soak) in a migration that has, as of §19's own correction, already run to completion on Core's side — the soak happened and ended without this key ever being externalized (Core's own runbook governed the soak's actual duration, not a value read by this service). Now that the migration is done, this key has no future phase left to configure either; it is retained here only as a historical artifact of this document's original config-philosophy example, not a still-pending gap.
- **`featureFlags.webhookInvalidation`** gates a feature (push-based cache invalidation) that CAT-D3 explicitly defers, not builds — "deferred, not rejected... revisit if the TTL-only window proves operationally painful." A flag with no corresponding feature to gate would be dead configuration; this key becomes real only if and when the deferred feature is actually built.

Both are correctly represented in this document (so a reader knows they're coming) without a matching code stub that would otherwise sit unused.

---

## 13. Deployment and Scaling

### 13.1 Topology

Runs in the `iam` namespace alongside its sibling services, at 2 replicas (§11's "sufficient for MVP load" judgment, tracked as an open confirmation item, **CAT-Q5**, §16), behind a Pod Disruption Budget. No public ingress — every route is either `platform_operator`-gated operator tooling or a mesh-internal, `iam-system`-role-gated `/api/v1/internal/*` call (§10); no Envoy route terminates here for ordinary tenant traffic beyond CAT-6/CAT-7's own authenticated-caller reads.

**Shutdown and memory (v1.54).** On SIGTERM the server keeps serving for `SHUTDOWN_DELAY` (5 s) so the endpoint removal reaches kube-proxy and the gateway before the listener closes (done in the app because the distroless image has no `sleep` for a `preStop` hook), then drains for up to 30 s (API), then stops the metrics server (10 s) in parallel with the audit Runner (10–15 s, `auditStopTimeoutFor`), then flushes logs and traces (5 s), within `terminationGracePeriodSeconds: 55` (45 before v1.55, 50 before v1.58). Helm sets `GOMEMLIMIT: 230MiB`, about 90% of the 256Mi memory limit, so the Go runtime collects harder near the limit instead of being OOM-killed; it must move with `resources.limits.memory`.

**AL-5 audit delivery adds no workload (v1.40; `platform-audit` since v1.58).** The library's `Runner` is a goroutine in every API pod (`newAuditOutbox`, §7.6.1), not a new Deployment, CronJob or sidecar, so the chart still ships one Deployment at 2 replicas. Every replica delivers concurrently; the Runner claims rows under a lease, so replicas never double-claim a row and scaling the Deployment scales delivery with no coordination. On shutdown the Runner keeps delivering through the API drain and is stopped by `runner.Stop` after it, in parallel with the metrics server's shutdown; a delivery it interrupts stays `pending` and is retried under the same key after its lease lapses.

### 13.2 Repository and package layout

`yourorg/catalog-admin-config`, one-repo-per-microservice, following the identical Clean Architecture layout every sibling service uses (§3) — no deviation introduced by this being the smallest service in the stack.

### 13.3 Scaling triggers

| Signal | Action |
|---|---|
| CAT-I1/CAT-I2 request rate exceeds what 2 replicas comfortably serve (unexpected at MVP — every consumer already caches at 600 s, §6) | Add replicas; no code change, since there is no per-tenant state to shard or rebalance (§2 — this service has no concept of "tenant") |
| `cat:departments`/`cat:plans` cache hit ratio drops sustained | Investigate Valkey health before adding replicas — a cache-layer problem, not a compute one, given this service's read pattern is small-payload and highly cacheable by construction (§5.4) |
| Sustained CPU/memory > 70% | Revisit replica count — would itself indicate load far beyond this document's MVP assumptions (§2: "read-heavy, write-rare... writes happen only on operator action") and warrants investigation before simply scaling |

Unlike every sibling service with a tenant-scoped or externally-stateful workload, this service has no sharding, no per-tenant hot spot, and no external-system capacity ceiling to plan around — its scaling story is the simplest in the IAM stack, a direct consequence of §2's "small... service" framing.

**Deliberately no `prometheus-adapter`/custom-metrics HPA config, cross-checked directly against `iam-user-profile/deploy/monitoring/prometheus-adapter-rule.yaml`** (v1.20) — that sibling maps the gincommon HTTP request counter (now `platform_http_requests_total`) to a request-rate custom metric so its HPA can scale on request rate instead of only CPU/memory. This service's own `deploy/helm/templates/hpa.yaml` scales on CPU (70%) and memory (75%) only, matching the table above exactly: request-rate growth is a manual "add replicas" trigger here, not an automated scale target, because at this service's read-heavy/write-rare MVP scale (§2) request rate isn't expected to spike independently of CPU/memory the way it might for a workload with bursty per-tenant traffic. Nothing missing — an RPS-based custom metric would be scope creep against this section's own "simplest scaling story" framing, not a gap.

### 13.4 Environments

Dev, staging, and production follow the platform-wide isolation model — dev/staging as namespaces within the non-production cluster, production as a fully separate cluster. Staging seeds its own copy of the ten system departments and three plan tiers independently of production's Wave-1 migration export (§19), so destructive testing (retiring a department, PATCHing a plan tier's limits) in staging can never touch production data — a property worth stating explicitly given how much of this service's own write-path testing (§14) is inherently mutation-of-shared-reference-data by design.

---

## 14. Testing Strategy

This service's testing surface is the simplest in the IAM stack: two catalog tables plus one delivery buffer, no RLS, no Keycloak, no SQS consumer, and a write path that is deliberately rare. Its two outward edges — the best-effort SNS/Glue publish (§7.2) and the background AL-5 delivery (§7.6.1) — are each tested against a stand-in (floci for SNS/SQS/Glue, an `httptest` fake for Audit Log), not a live peer.

**Tiers and gate.** `make test-ci` runs four tiers with `-coverpkg=./internal/...,./pkg/...` and merges them (`scripts/merge_coverage.py`): unit (`test/unit` plus the white-box packages in the Makefile's `TEST_INTERNAL_PKGS`; v1.40's `./internal/adapter/outbound/auditlog/...` left it at v1.58 with the package), postgres (`test/postgres`, `-tags=integration`), integration (`test/integration`, floci, `-tags=integration`), and e2e (`test/e2e`, `-tags=e2e`). CI's gate (`validate-test.yml`, `COVERAGE_THRESHOLD: '98'`) is **≥ 98%** merged; the last measured merged figure is **99.9%** (all four tiers, 2026-10-04); the one uncovered statement is `NotifyDepartmentChanged`'s unreachable `json.Marshal` error branch. `cmd/` is outside the gate; its helpers are tested (including `buildEventCodec` against a fake Glue endpoint), `main()` itself is not. The e2e tier's Go timeout is 7 minutes. `make metrics-lint` adds platform-gincommon's `metricslint` on the production scrape (`TestStandard_ProductionRegistrationOrder`), the metric-inventory drift check and the alert-runbook link check. The one property worth designing tests around is different from every sibling service's: this document repeatedly claims the extraction is **behavior-preserving** (§19 step 2: "same cached value, new origin"; §4.7's backward-compat table: "byte-identical before/after") — that claim is exactly what the contract-test tier below exists to verify, not just assert.

### 14.1 Unit tests

Table-driven, `core/service` use cases tested against mocked repository interfaces — no network, no containers. Coverage focus: the department lifecycle state machine (§4.2's D-1 through D-11, ported verbatim from the source LLD), the PLAN-6 merge rule as it applies to this service's own write-time validation (rejecting a non-scalar `feature_set` value, §4.6), and the nullable-limit (`NULL = unlimited`) semantics for `workflow_template_limit`/`tender_limit` (§4.2, CAT-D6).

Audit delivery (v1.40; `platform-audit` since v1.58) adds: `internal/core/domain/audit_test.go` (`AuditKey` stable per change and distinct across changes, the entry builders' diffs, a no-change PATCH returning no entry, the `iam_system` fallback actor, and `capMetadata`'s 8 KiB cap); `test/unit/audit_types_test.go` (every entry type known to Audit Log's taxonomy, or listed as deploy-ahead); `internal/adapter/outbound/postgres/audit_whitebox_test.go` (`AuditEnqueueConfig`, the library-entry mapping, nil entry, lock errors); `test/postgres/audit_test.go` (enqueue in the write's transaction and rollback on enqueue failure, the as-built adoption and adopted schema, app-role grants, delivery end to end through the Runner) and `audit_admin_test.go` (the `audit-admin` tool); and `cmd/catalog-admin-config/audit_delivery_test.go`/`auditadmin_test.go` (`loadAuditConfig` and the `AUDIT_SOURCE_SERVICE` default, a malformed `AUDIT_*` failing `validateRequiredEnv`, the legacy-metrics `Observer`, `auditStopTimeoutFor`, `audit-admin` usage errors). The library's own delivery, classification and client are tested in `platform-audit`.

### 14.2 Integration tests

`testcontainers`-based for Postgres, `miniredis`-based for Valkey — no Keycloak (this service has none). SNS/SQS/Glue are exercised only in the separate floci tier, `test/integration` (`glue_publish_test.go`, since v1.37, §7.4.1: Glue-framed publish with the registered `dataschema`, a decode-only consumer, a schema violation never reaching the queue, and an unregistered definition failing startup). `miniredis` stands in for Valkey rather than a `testcontainers` Redis module: it's an in-process, real-TCP-server implementation of the Redis wire protocol (`internal/adapter/outbound/valkey/cache_test.go`, `test/e2e/harness_test.go`), not a mock — the cache read-through/invalidation logic is genuinely exercised, just without a container to start. Coverage includes: the full department retirement/reactivation state machine against a real Postgres instance (verifying the DB-layer triggers in §4.5's DDL fire correctly, not just the service-layer checks), optimistic-lock conflict behavior on concurrent CAT-2/CAT-5 writes, and `cat:departments`/`cat:plans` cache population/invalidation against `miniredis`. Every test in this tier (and in the end-to-end tier, §14.4) runs concurrently via `t.Parallel()` — each already provisions its own fully isolated container/pool, so there is no shared state a concurrent run would race on (v1.26). Audit delivery against real Postgres is `test/postgres/audit_test.go`: CAT-1/CAT-2/CAT-5 enqueue their entries; a no-op PATCH and a `409` enqueue nothing; a plan write with no operator identity records `iam_system`; an enqueue failure rolls back the business write; the claim/retry/fail/delete lifecycle and its errors; the app role's `DELETE` grant; delivery end to end through the real AL-5 client against an `httptest` Audit Log; and the claim lease followed by the `MarkRetry` backoff. `test/postgres/plan_window_test.go` covers the seeded `audit_query_window_days` values (now in `000001`) and the CAT-5 patch of `audit_query_window_days` with its audit diff.

### 14.3 Contract tests

Two contract surfaces:

- **HTTP contract** (§5): every CAT-1 through CAT-I2 endpoint's request/response shape validated in CI, with a dedicated suite exercising the exact shapes §5.4's documented examples commit to — a break here means Core's or Group Mapping's own cache-population code (which this document asserts will work unmodified against these shapes) is now wrong, which is a cross-team-notification-worthy event, not merely a failing test.
- **Behavior-preservation contract** (specific to this service's extraction claim): a snapshot comparison of `planDefaults(plan)`'s output — computed against Core's pre-cutover local `plans` table and against this service's post-seed `plans` table — asserted byte-identical for all three tiers, directly testing the claim in §4.7/§19 step 2 rather than trusting the seed data was transcribed correctly by inspection alone. Run once, in staging, as a migration-verification gate before the Wave-1 write cutover (§19 step 3) proceeds.

### 14.4 End-to-end tests

A single chain, run against staging: operator creates a custom department (CAT-1) → activates it via Core's `POST /api/v1/tenants/:id/departments` (P-24, outside this service) → operator retires the department (CAT-2) → asserts Core's next `om:departments`-cache-backed activation attempt against it is rejected within the documented TTL window (§6, CAT-D7) — the one end-to-end property this document makes an explicit operational claim about, and therefore the one most worth testing across the service boundary rather than trusting each side's unit tests in isolation.

In-repo, `test/e2e` (`-tags=e2e`) drives the real router (`NewRouter`) over HTTP against real Postgres and `miniredis`. `test/e2ebinary` (`-tags=e2ebinary`, v1.54) starts the real compiled binary against the docker-compose stack (Postgres, Valkey, floci SNS/SQS/Glue) and a fake Audit Log, the one tier that runs `main()`: readiness, the metrics port and identity, a CAT-1 write whose `DepartmentCatalogChanged` arrives Glue-framed on `catalog-orgm-q` and whose audit entry reaches Audit Log, the `iam-system` refusal, startup failure on missing env, and graceful shutdown. CI runs it as the parallel `e2e-binary` job in `validate-test.yml` (iam-authz-enrichment's pattern); it is not part of the coverage gate. Since v1.40 `test/e2e/audit_test.go` asserts that operator CAT-1/CAT-2/CAT-5 calls enqueue entries carrying the caller's identity, and that rejected writes enqueue nothing.

### 14.5 Migration tests

Every migration in §19 is tested for forward-only application against a snapshot of the previous schema version. The Wave-1 cutover's four stages are each tested independently in staging (per §13.4's isolated staging environment) before being run against production: expand (schema created, seed data matches Core's exported rows exactly), cut-over-reads (Core's/Group Mapping's cache-population code produces identical cached values pre/post, per §14.3's behavior-preservation contract), cut-over-writes (a write to a retired O-1/O-2/O-5/O-6 route returns `410`, never silently succeeds against Core's now-unreplicated copy), and contract (the FK-to-app-check conversion is verified against a deliberately stale cache to confirm the documented fail-safe behavior in §9, before Core's tables are actually dropped).

This service's own migrations (§4.4) are applied by every `test/postgres`/`test/e2e` container at startup, so `000001` runs in CI on every build. `TestPlanWindow_SeededToHLDValuesWithoutBumpingVersions` checks that the seeded quota values and audit window values match HLD §6.2/§6.6 without moving any `record_version`, and `TestPlanWindow_CheckRejectsNonPositive` checks the `plans_audit_query_window_days_positive` CHECK.

### 14.6 Chaos and failure-injection tests

Not run as a separate quarterly exercise, unlike a service with an external stateful dependency (Keycloak, an event bus) — this service's entire failure surface is already covered by §9.3's failure matrix and its own straightforward causes (DB down, pod down, cache miss, Audit Log unreachable or rejecting). The Audit Log cases are injected deterministically rather than by chaos: `test/postgres/audit_test.go`'s end-to-end delivery runs the Runner against an `httptest` fake, and `platform-audit`'s own tests inject the `429`/`5xx`/`4xx`/transport errors and failing claims. The one scenario worth deliberately injecting: a CAT-I1/CAT-I2 call failure coinciding with a consumer's primary cache **and** stale-if-error key both being empty (a brand-new Core/Group-Mapping replica's very first request, §9.3) — verified as part of Core's/Group Mapping's own chaos-testing surface, not this service's, since the assertion being tested (does the caller correctly return `503 catalog_unavailable` rather than a wrong answer) lives entirely in the caller's code.

---

## 15. GDPR, Data Lifecycle, and Compliance

### 15.1 What PII actually passes through this service

**The catalog itself holds none.** Both `departments` and `plans` are global, operator-managed reference data: a department's `code`/`name` and a plan tier's entitlement columns describe the *catalog*, never a person.

**Audit delivery carries operator identity (v1.40, corrected v1.42).** Since CAT-D14, each CAT-1/CAT-2/CAT-5 audit entry records the acting `platform_operator`'s **user ID**, **client IP address** and **`User-Agent`** (§7.6.1). These are personal data about platform staff, not about tenants' data subjects. They are held in `pending_audit_entries` only until Audit Log accepts the entry; delivered rows are deleted, normally within seconds, and parked `failed` rows keep them until an operator replays or removes the row. From then on the entry is Audit Log's record, under its retention and GDPR rules (Audit LLD §15; `config.*` entries are `security_3y`). This service keeps no copy. The same identity also appears in structured request logs (§11.3), as it does for every operator action platform-wide. No tenant end-user data ever enters an audit entry here: only operators can write, and the payload describes catalog rows.

### 15.2 This service's role in tenant offboarding and GDPR erasure

None. Unlike a service that performs the platform's actual identity-data erasure, or Core Org & Membership and User Profile (each of which scrubs its own tenant-scoped and user-scoped PII rows on offboarding), this service holds no row that references a `tenant_id` (§2.2) — there is structurally nothing for a tenant-offboarding cascade to reach here. The only user identifier it ever stores is the acting **operator's** user ID (with IP and `User-Agent`) inside an undelivered `pending_audit_entries` row (v1.40, §15.1). That is platform staff identity, not a tenant's user, and it leaves this service when the row is delivered to Audit Log; erasure or pseudonymisation of a delivered entry follows Audit Log's own GDPR rules, not this service's. A tenant's departments simply stop being *activated* against (their `tenant_departments` rows are handled entirely by Core's own offboarding cascade); the global `departments`/`plans` catalog rows themselves are never touched by any tenant's lifecycle, because they are not that tenant's data in the first place.

### 15.3 Data residency

All three tables (`departments`, `plans`, `pending_audit_entries`) live in the platform's single active region alongside every other IAM service's database — this service introduces no new residency surface, and, having no per-tenant rows, has no tenant-specific residency question to answer in the first place. Audit entries leave only for the in-cluster Audit Log Service (§10.6), whose store's residency is Audit Log's concern.

### 15.4 Retention schedule summary

| Data | Retention | Owner |
|---|---|---|
| `departments`/`plans` catalog rows (active or retired) | Indefinite — operator-managed reference data, never purged (D-4/D-6: retirement is `is_active=false`, never deletion) | This service |
| `pending_audit_entries` rows (v1.40) | Until delivered: a delivered row is deleted by `platform-audit`'s Runner, normally within seconds of the write. A `failed` row is kept until an operator handles it with `catalog-admin-config audit-admin` (requeue, discard or resolve, §20.6); a discarded or resolved row becomes `disposed` and is purged by the Runner after `AUDIT_DISPOSED_RETENTION` (90 days by default, §12); rows accumulate durably, undeleted, while delivery is off (`AUDIT_LOG_BASE_URL` unset). No row holds tenant data. | This service (transient buffer, §4.2) |
| Audit-log entries for CAT-1/CAT-2/CAT-5 writes | Audit Log's retention tier for the entry type (`config.*` entries are `security_3y`, Audit LLD §15); integrated since v1.40 (CAT-D14, §7.6.1) | Audit Log Service |
| `cat:departments`/`cat:plans` cache | 60 s TTL, no durable retention (§6) | This service (Valkey) |

No maintenance/pruning job exists for this service (§19.4). Catalog rows are never deleted. The only deletions are `platform-audit`'s Runner removing each `pending_audit_entries` row once Audit Log accepts it, which is delivery, not retention pruning, and its purge of `disposed` rows after `AUDIT_DISPOSED_RETENTION` — rows an operator already discarded or resolved with `audit-admin`. Nothing deletes a `failed` row automatically.

---

## 16. Open Questions and Sign-off Register

Following the same classification convention as the sibling LLDs (Groups **A** — cross-document amendments requiring another document's sign-off, **B** — product/cross-team decisions to confirm, **C** — resolved, recorded for traceability, **D** — deferred, not blocking implementation), with items under the **CAT-Q#** prefix — distinct from this section's own Decision Register subsection (**CAT-D#**, immediately below, which records decisions this document has already made) and from the source LLD's `A#`/`B#`/`C#`/`D#` numbering. None of the items below blocks this document's "Approved for implementation" status — each states explicitly what, if anything, it is still waiting on.

### Decision Register

| # | Decision |
|---|---|
| CAT-D1 | `departments` and `plans` are extracted as a **combined** service rather than two separate services, because both share the identical "global, no-RLS, operator-write-only, mesh-readable" shape and neither has any relationship to the other's write path — splitting them further would multiply deployment overhead with no isolation benefit. |
| CAT-D2 | The per-tenant feature-flag override delta (`tenants.feature_flags`) is **not** relocated to this service, despite ADR-0007's "`tenant_feature_flags`" shorthand — see Document 1 §4.1. This service owns the baseline only; Core owns the override and the merge. |
| CAT-D3 | Cross-service cache invalidation for `om:departments`/`om:plans`/`gm:departments` is **TTL-only at ship time**, not push-based — continuing the existing `om:plans`/PLAN-3 precedent rather than introducing new coupling. A push-based invalidation option (Catalog Service calling a consumer-registered webhook on write) is deferred, not rejected; revisit if the ~10-minute worst-case propagation window (600 s TTL) proves operationally painful. |
| CAT-D4 | A "stale-if-error" secondary cache key (24 h TTL) is added on every consumer of CAT-I1/CAT-I2, closing the "cold cache coincides with Catalog Service outage" gap that a TTL-only design would otherwise leave as a hard failure on admin/JIT write paths. |
| CAT-D5 | The two previously-undocumented department reads receive catalogue IDs **CAT-6**/**CAT-7** in this service's own numbering rather than being shoehorned into the legacy `O-` numbering, since they never had an ID to preserve continuity with. |
| CAT-D6 | Nullable `workflow_template_limit`/`tender_limit` with `NULL = unlimited` is the shipped representation (not a `-1` sentinel), per the O&M LLD's own recommendation at the point this table was first specified. |
| CAT-D7 | The TTL-only propagation window adopted for CAT-D3 is accepted for `departments` as well as `plans`, even though it now bounds a correctness-adjacent access gate (D-5/TD-1 — no new activation against a retired department) rather than only an entitlement value. A department retirement can take up to the consuming cache's TTL (600 s, up to 24 h under stale-if-error) to be honored tenant-side; this is accepted rather than requiring active invalidation for departments specifically, on the reasoning that department retirement is a rare, planned operator action that can tolerate the same bound already accepted for plans (§6). Revisit alongside CAT-D3 if this proves operationally painful in practice. |
| CAT-D8 | **CAT-I1/CAT-I2 keep the `/api/v1` prefix** (`GET /api/v1/internal/departments`, `GET /api/v1/internal/plans`), superseding this document's original v1.0/v1.1 spec of a prefix-free `/internal/*` mesh-internal namespace. Discovered during a code-vs-LLD comparison against the shipped `iam-catalog-admin` implementation: the prefix-free convention was never built — `main.go` nests the `/internal` route group under the same `/api/v1` group as every other route — and, more importantly, `iam-org-membership`'s already-built and deployed `CatalogAdminClient` calls `/api/v1/internal/departments`/`/api/v1/internal/plans` verbatim (confirmed in that repo's outbound client and corroborated by this repo's own `CACHE_DESIGN.md`/`README.md`). Changing the route to match the original design intent would be a breaking change against a live, integrated cross-service contract, requiring coordinated changes in two repositories — not a fix contained to this service. Decision: retroactively bless the shipped path as the specification; "mesh-only" is (and was always meant to be) an authorization/network property (`iam-system` role + NetworkPolicy), not a URL-namespace property, so no isolation guarantee is actually lost by keeping the prefix. |
| CAT-D9 | **The error-envelope's `error` field now always matches `code`, including when a handler overrides `code` with a more specific sub-code via `WithDetails`.** Discovered via a code-vs-LLD reconciliation against §17's error taxonomy: `duplicate_code` (over the `conflict` sentinel) and `invalid_uuid` (over the `validation_error` sentinel) both left `error` on the generic sentinel after `code` was overridden, because the envelope builder (`errorResponseWithDetails`) set `error` before merging the override and never revisited it. Fixed at the shared builder, not per call site, so the guarantee — already stated as an invariant in this service's own handler tests before this fix existed — now actually holds for every current and future sub-code. |
| CAT-D10 | **This service does not build a local stand-in for the CAT-1/CAT-2/CAT-5 audit trail (§7.6), despite the HLD (§5.7) defining a real Audit Log Service — CAT-1/2/5 writes remain covered only by structured request logging until that service's direct-write contract is specified.** This document previously asserted entries were "shipped to the platform's Audit Log service... via whatever synchronous or async audit-write path the shared `platform-gincommon` middleware already provides." That overstated what exists: the Audit Log Service is real in the HLD (§5.7) and its §9.4 catalog-scope note names a "direct audit write" category for non-bus-event entries like `TenantSettingChanged` that CAT-1/2/5 would belong to by the same pattern — but no LLD on the platform specifies that mechanism's actual contract (no ingest endpoint, no client port, no schema), and no `iam-audit-log` repository exists to call. Cross-checked against `org_membership_lld_5.md` (the platform's most mature LLD, which documents three outbound client ports in full detail and explicitly audited port-completeness in its own rev 1.25) — it too has no audit client despite referencing `TenantSettingChanged` audit entries dozens of times. This is a platform-wide gap between the HLD's stated architecture and every service's actual integration, not something specific to this service. A local `audit_log` table was briefly built and then removed after this was discovered: an interim table built against no known contract risks being the wrong shape once the real one is specified, and this document's job is to describe what's actually integrated, not to paper over a platform-wide gap with a one-off. Tracked as an open item (**CAT-Q7**, §16) rather than resolved here. |
| CAT-D11 | **`/readyz` fails on a Valkey-only outage even though CAT-FAIL-1 calls this service's cache "advisory."** *(§9.4)* "Advisory" is true of a single cache miss/`DEL` failure — it falls through to Postgres with no wrong answer, per-request. It is not true of a *sustained* Valkey outage at the service level: `readyz` (`router.go`) checks `cache.Health(ctx)` independently of Postgres and returns `503` if it fails, pulling the pod out of load-balancer rotation even while Postgres is fully healthy (tested: `TestReadyz_ValkeyDown_Returns503`). Kept deliberately: without this check, every request would silently fall through to Postgres for the duration of the outage, amplifying DB load with no external signal that anything is degraded until Postgres itself buckles under the extra traffic — `readyz` failing fast surfaces the problem instead. Accepted trade-off, not a bug: a pure cache outage now costs availability (writes/reads route to other replicas or fail `503`) that CAT-FAIL-1's per-request framing doesn't, by itself, prepare a reader to expect. Revisit only if Valkey-outage frequency in practice makes this trade-off net negative. |
| CAT-D12 | **`x-tenant-id` remains a required header on every route, 401-enforced by `IdentityBridgeMiddleware`, even though this service reads `TenantID` nowhere else and has no tenant concept (§2.2).** The header is also logged, unredacted, as `tenant_id` on every request line via `platform-gincommon`'s shared logging middleware (§11.3). Kept rather than dropped: every other IAM service requires the same gateway-injected identity-header set, and the API gateway injects `x-tenant-id` uniformly regardless of which backend service is being called — carving out a per-service exception here (accept requests missing a header every other route in the platform requires) was judged more coupling risk (a gateway/contract-test change scoped to one service) than the cost of one unused, harmlessly-logged header. Revisit if this service's request-validation contract is ever revisited platform-wide. |
| CAT-D13 | **`catalog_admin_request_duration_seconds` is a Histogram, reversing v1.6's original Summary choice.** *(§11.2)* v1.6 chose a Summary specifically because this document's own metrics bullet named the label `quantile`, matching a Summary's exposition shape — a deliberate, previously-audited decision (v1.15's reconciliation pass explicitly confirmed "the Summary-vs-Histogram 'quantile' choice" matched between doc and code). That choice is reversed here: prompted by a direct comparison against `iam-org-membership`'s own `deploy/monitoring/slo-rules.yml` (multi-window multi-burn-rate SLO alerting, SRE book Ch. 5), a Summary's client-side-computed quantiles cannot answer "what fraction of requests were under 40 ms" (only "what was the 99th percentile"), and cannot be aggregated across routes or pods with `histogram_quantile()` the way a Histogram's `_bucket` series can — both are required to compute a genuine error-budget burn rate. Bucket boundaries (`5/10/15/20/30/40/50/75/100/250/500/1000/2500` ms) are chosen to land exactly on §11.1's own SLO thresholds, so a burn-rate query's `le` selector is exact, not interpolated. The label set is unchanged (`route` only — no `quantile`, no new `method` label: every route in §5.3 that serves more than one HTTP method already carries the *same* §11.1 latency target for both methods, so no method-level split was needed to keep the three new burn-rate SLOs, §11.5, accurate). `Observe()`'s call site (`router.go`'s `requestMetricsMiddleware`) is unchanged — `prometheus.Observer` is satisfied by both metric types, so this was a constructor-only code change (`internal/adapter/outbound/metrics/metrics.go`), not a call-site rewrite. |
| CAT-D14 | **Accepted and shipped (v1.40): CAT-1/CAT-2/CAT-5 are audited through Audit Log's AL-5 direct-write ingest, delivered from a durable same-transaction `pending_audit_entries` buffer by a background drainer (§7.6.1).** This carries out CAT-D10's own stated fix, now that Audit LLD rev 0.13 (AL-D1) specifies the contract, and after Audit Log's 2026-09-24 decision to record global Catalog entries under a platform-scope tenant sentinel (operator-queryable, never returned by tenant AL-1 queries). Mapping: `config.department.created`/`config.department.updated`/`config.plan.updated`, with `source_event_type` `DepartmentCreated`/`DepartmentUpdated`/`PlanUpdated`. These are AL-5 provenance names, not SNS events. Durable delivery was chosen over Audit's fire-and-forget in-memory retry because a restart must not lose an entry; it follows `iam-realm-provisioner`'s `config.idp.changed` pattern. The enqueue lives inside the existing repository write transactions, and the caller identity travels on the context via `port.WithAuditRequest`. That kept the repository ports and service signatures unchanged, with no `TxRunner` seam; CAT-FAIL-3 is amended accordingly. The buffer is not the stand-in CAT-D10 rejected: rows are deleted on delivery, and Audit Log is the store of record. The sentinel's value is configuration (`AUDIT_PLATFORM_TENANT_ID`), because Audit Log owns it. |
| CAT-D15 | **Catalog owns `plans.audit_query_window_days` (v1.41): a typed `int NOT NULL CHECK (> 0)` column seeded to HLD §6.6's 365 / 1095 / 2555 days, editable through CAT-5 and served on CAT-4/CAT-5/CAT-I2.** It closes the last open item of Audit LLD AL-Q13. The ownership and the values were already settled upstream; nothing needed a new decision: HLD §7.3's `plans` DDL includes `audit_query_window_days int NOT NULL`, HLD §6.6 lists the per-tier windows and says every matrix value is `plans`-table configuration, and Audit LLD §4.2 states that "the plan→days map is owned by Catalog (`plans.audit_query_window_days`, HLD §6.6)". A typed column was chosen over a `feature_set` key for two reasons. The HLD specifies it that way, and a typed column gets a real constraint. A `feature_set` key would have been untyped, and it would have entered Core's PLAN-6 baseline⊕override merge, where a per-tenant override of an audit query window has no defined meaning. No upper bound is enforced: a window longer than the 7-year compliance retention is harmless, since there is simply nothing older to show. The migration backfills without bumping `record_version` (§4.4). Adding the field is additive for CAT-I2's existing consumer (Core ignores unknown fields). |
| CAT-D16 | **`plans.model_tier` added as a typed column (v1.50, CD-41 TL decision 2026-10-15): `text NOT NULL CHECK (model_tier IN ('basic','standard','premium'))`.** Seed values (pending Product confirmation): starter→basic, pro→standard, enterprise→premium. `model_tier` is a catalog grant consumed by Entitlements and rendered into the Model Gateway allow-list. It is a typed column, not a `feature_set` key, because it is a discrete scalar category, not an on/off feature flag — the same reasoning that makes `audit_query_window_days` and `api_rate_limit_rps` typed columns rather than `feature_set` entries. Null is rejected (column is `NOT NULL`). CAT-5 validates the enum at the service layer before touching the DB. The list of models per tier is owned by the LLM team; this column holds only the tier label. Migration path: in-place edit of `000001_init_schema` (pre-production; no environment has applied an earlier history). The CD-28 TL decision (dedicated_workflow_queue: Enterprise only, via `feature_set`) is shipped at the same revision as a seed-data-only change — no schema change required; `feature_set` already exists. **CD-28 downstream recompute note:** Core (iam-org-membership) merges `plans.feature_set` into `tenants.feature_flags` at plan-change time only (PLAN-6, I-8). Existing Enterprise tenants will NOT automatically receive `dedicated_workflow_queue` until their plan record is recomputed. Core needs either (a) a `PlanCatalogChanged` handler that triggers a recompute for affected tenants, or (b) a one-off backfill migration. This is Core's concern, not Catalog's — Catalog's seed is correct from this revision forward for new or re-provisioned tenants. **CD-37:** residency is not plan-gated (CD-37 TL decision); residency is chosen by the Tenant Owner and stored in Core. No residency or `strict_residency` column or `feature_set` key exists in this service. **CD-45:** `feature_set` contains paid plan features only (CD-45 TL decision); dotted keys (`"llm.refiner.*"` style) are LLM team rollout flags and must not appear in the plan catalog. CAT-5 rejects any `feature_set` key containing `"."` with `400 invalid_feature_value`. **CD-2:** NULL semantics unchanged (CAT-D6): nullable limits remain `NULL = unlimited`; `api_rate_limit_rps` and `model_tier` are both NOT NULL. **CD-31 (RESOLVED v1.52):** RFC 9457 Problem Details adoption complete. All error responses now use `application/problem+json` with `errorCode` (UPPER_SNAKE_CASE). See §17 for the updated error taxonomy. **CD-18:** queue spelling confirmed `-notification-q` throughout; no `-notif-q` found anywhere in docs or config. |

### Group A — Cross-document amendments

**CAT-Q3 — ADR-0007 Action Item 6's "full `NOT VALID`→drop sequence" is referenced by Document 1 but not written out at that level of mechanical detail here.** *(§19)* Document 1's own risk register (§12 of that document) tracks "Full `NOT VALID`→drop sequence" for the FK losses (`fk_tenants_plan`, `fk_td_department`, `fk_gdm_department`) as ADR-0007 Action Item 6. This document's §19 describes the FK-to-app-check conversion at the ordering level (convert before drop) but does not itself reproduce `NOT VALID`/`VALIDATE`-style mechanics, since the conversion targets are being *dropped*, not validated in place — there is no Postgres constraint left to `VALIDATE` on Core's side once the FK is gone. **Status: Overtaken by implementation, sign-off still open (updated v1.23)** — §19's Contract step has already executed using exactly this mechanism ("convert to app-level check, then drop"), so this is no longer a precondition blocking anything; what remains open is purely a documentation/traceability question — confirmation from whoever owns Action Item 6 that this was what it referred to, and that no separate mechanical write-up is still expected. Recorded here rather than silently closed, since that confirmation was never actually obtained before implementation proceeded.

### Group B — Product / cross-team decisions to confirm

**CAT-Q1 — Consumer-side cache TTLs are this document's proposal, not a confirmed commitment from the teams that implement them.** *(§6)* The 600 s TTL for `om:departments`/`om:plans`/`gm:departments` and the 24 h stale-if-error TTL are design choices this LLD makes on behalf of code that lives in Core's and Group Mapping Service's own repositories, not this service's. **Status: Overtaken by implementation (updated v1.23)** — this item's own gate ("before their cache-population code is implemented") has already passed: §19 step 2 states Core's/Group Mapping's cache-population code has been implemented and is live, using exactly these TTLs. No record of the explicit confirmation this item sought exists; production behavior at these TTLs is the de facto confirmation, but that is different from the owning teams having actually signed off. Recorded here for traceability rather than silently marked resolved, the same way this document's own convention treats every other case where implementation outran a documented precondition.

**CAT-Q2 — Wave-1 `410 Gone` soak-period duration is not given a concrete length.** *(§19 step 3)* §19 states that Core's retired handlers return `410 Gone` "for one release" before removal, but does not state a minimum wall-clock duration (days/weeks) or a monitoring-confirmed exit criterion beyond "any caller that missed the tooling cutover." **Status: Overtaken by implementation (updated v1.23)** — the step this item gates ("before the Contract step is scheduled") has already run: §19 step 4 is marked "done," and step 3's own text confirms the soak "already ran to completion" before the retired handlers were removed. Whatever duration was actually used was never captured as a concrete number here; nothing further to schedule, but the gap between "no concrete duration was ever agreed" and "the soak ran anyway" is recorded rather than erased.

**CAT-Q5 — Two-replica capacity sizing and the proposed §11.1 SLO figures are this document's own judgment, not confirmed by SRE/platform capacity planning.** *(§11, §13.1)* Mirrors the source LLD's own precedent for flagging an unconfirmed capacity assumption rather than presenting it as settled. **Status: Proposed** — needs the platform SRE team's confirmation that 2 replicas and the §11.1 SLO targets are appropriate, particularly since no sibling LLD's own SLO table already specifies numbers for this service's operator-facing endpoints to inherit.

### Group D — Deferred decisions (not blocking implementation)

**CAT-Q4 — Webhook-based active cache invalidation (CAT-D3/CAT-D7).** *(§6, §16)* Already recorded as deferred-not-rejected in CAT-D3; restated here only for register completeness. **Current state:** TTL-only. **Trigger:** revisit if the 600 s (departments) / 24 h (stale-if-error) propagation window proves operationally painful in practice, per CAT-D3's own stated revisit condition.

### Group C — Resolved (recorded for traceability)

**CAT-Q7 — Resolved (v1.40): CAT-1/CAT-2/CAT-5 writes have a durable audit trail in Audit Log.** *(§7.6, §7.6.1, §16 CAT-D10/CAT-D14; Audit LLD AL-D1, AL-Q13)* Opened at v1.10, when no Audit Log ingest contract existed. The trigger fired when the Audit Log LLD (rev 0.13) specified AL-5. Catalog specified its side at v1.39 and raised one blocker: AL-5 requires `tenant_id`, and Catalog writes are global. Audit Log resolved that on 2026-09-24 with a platform-scope tenant sentinel (platform-owned entries, never returned by tenant-facing AL-1, queryable by operator audit access) and confirmed Catalog may integrate. v1.40 ships the pending-entry delivery flow (§7.6.1), with unit, postgres and e2e coverage. **Remaining (not blocking closure):** Audit Log published the sentinel in rev 0.15, `00000000-0000-0000-0000-0000000000b1` (`platform_tenant`, AL-Q16 → AL-D14, scoped to all three Catalog entry types), and the Helm chart now sets it. Audit Log confirmed its mesh address in rev 0.17 (**AL-Q17** resolved): `http://iam-audit-log.iam.svc.cluster.local:8080`. The chart sets it as `AUDIT_LOG_BASE_URL` (v1.44), so delivery is on by default, and nothing remains open for CAT-Q7.


Decisions already made and recorded are tracked in this section's own Decision Register subsection (above) as **CAT-D1** through **CAT-D15** and are not duplicated here — that register *is* this document's Group C, using its own established prefix rather than a second one.

---

## 17. Appendix — Error Taxonomy

Every error response from this service uses the platform-wide `gincommon.ErrorResponse` shape, identical to every sibling service:

```jsonc
{
  "error": "system_department_cannot_be_retired",
  "code": "system_department_cannot_be_retired",
  "status": 422,
  "message": "system department cannot be retired",
  "trace_id": "4bf92f3577b34da6a3ce929d0e0e4736",
  "request_id": "req_01hz..."
}
```

`trace_id`/`request_id` are both read via `platform-gincommon` helpers (`gincommon.TraceIDFromContext(c)`/`RequestIDFromContext(c)`, with a header fallback for the latter) in `newErrorResponse` (`internal/adapter/inbound/http/errors.go`) — the same source `HandleError` (`middleware.go`) uses for its own structured log line, so a client's `trace_id` and the corresponding server-side log entry always agree (v1.28 fixed a prior inconsistency where `errors.go` read the trace ID via the raw OTel SDK instead).

Some codes carry additional, code-specific data beyond the six fields shown above. This is **not** a nested `details` object/array — every extra field is merged flat onto the top-level response body by `errorResponseWithDetails` (`internal/adapter/inbound/http/middleware.go`), from a `map[string]any` a handler/service attaches via `domain.DomainError.WithDetails(...)`. For example, `optimistic_lock_conflict` (below) actually responds:

```jsonc
{
  "error": "optimistic_lock_conflict",
  "code": "optimistic_lock_conflict",
  "status": 409,
  "message": "record version conflict",
  "record_version": 4
}
```

`ErrorResponse` (the Swagger-facing DTO) previously also declared a generic `Details []ValidationError` field for this — removed, since no `newErrorResponse` call site ever populated it (every call passed `nil`) and its Swagger schema was advertising a nested-array shape that no response ever actually sent. The "extra field" column below documents, per code, what a client can expect instead.

| `code` | HTTP | Extra field(s) | Meaning |
|---|---|---|---|
| `validation_error` | 400 | — | A request body fails a field-level check — malformed JSON, a required field missing (CAT-1's `code`/`name`), a `code` outside `^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`, a `name`/`display_name` over 200 characters or containing control characters (both trimmed before storing; the body carries `field`), a Postgres data exception (SQLSTATE class `22`, e.g. a NUL byte) that got past those checks, a negative `workflow_template_limit`/`tender_limit`/`trial_duration_days`, an `audit_query_window_days` below 1, a negative `llm_token_quota_monthly`/`api_request_budget_monthly`/`api_rate_limit_rps` (null = unlimited is allowed, negative is not), a blank `display_name`, or an unrecognized `custom_branding` value (CAT-5), or a missing/zero `record_version` (CAT-2/CAT-5). The generic 400; `no_mutable_field`/`invalid_feature_value`/`invalid_uuid` below are its more specific siblings. |
| `unsupported_media_type` | 415 | — | *(added v1.23 — previously reachable but undocumented.)* A `POST`/`PUT`/`PATCH` request's `Content-Type` isn't `application/json` (`RequireJSONContentType`, wired into the protected middleware chain ahead of every write route). |
| `request_entity_too_large` | 413 | — | *(added v1.23 — previously reachable but undocumented.)* Request body exceeds the 1 MB cap, enforced twice: a `Content-Length` pre-check and `http.MaxBytesReader` as a second line of defence for chunked requests without a declared length (`middleware.go`, `router.go`). |
| `invalid_uuid` | 400 | — | A path parameter (e.g. CAT-2/CAT-7's `:id`) is missing or not a valid UUID (`parseUUIDParam`). A sub-code over the `validation_error` sentinel (CAT-D9) — the response's `error` field also reads `invalid_uuid`, not `validation_error`. |
| `no_mutable_field` | 400 | — | CAT-2 request body has neither `name` nor `is_active` set, or a CAT-5 body sets none of its patchable fields (§5.4). |
| `invalid_feature_value` | 400 | `key` (string) | CAT-5's `feature_set` contains a non-scalar value — nested objects/arrays are barred (PLAN-6(d), §4.6). `key` names the offending `feature_set` key. |
| `missing_identity_headers` | 401 | — | The gateway-injected `x-user-id`/`x-tenant-id` header is absent or not a valid UUID (`IdentityBridgeMiddleware`), or an operator/internal handler's defense-in-depth re-check (`requireOperator`/`requireSystem`) finds no identity context at all. |
| `insufficient_role` | 403 | — | The caller lacks the role a route requires — `platform_operator` for CAT-1/CAT-2/CAT-3/CAT-4/CAT-5; `iam-system` for CAT-I1; `iam-system` OR `commercial-system` for CAT-I2/CAT-I2a (CD-19, v1.49/v1.61) — or calls an operator route as a service identity (`x-user-id: iam-system` or `commercial-system`), which is for the internal reads only (v1.54, v1.55). |
| `department_not_found` | 404 | — | No `departments` row exists for the given ID (CAT-2, CAT-7). |
| `plan_not_found` | 404 | — | No `plans` row exists for the given tier code (CAT-4, CAT-5). |
| `field_immutable` | 422 | `field` (`"code"` or `"is_system"`) | CAT-2 request body includes `code` or `is_system`, neither of which is patchable through this endpoint (D-2/D-10, D-7/D-11). `field` names which one was sent. |
| `system_department_cannot_be_retired` | 422 | — | CAT-2 attempted to retire a department with `is_system = true` — clearing `is_system` requires an operator migration, not an API call (D-7, D-9/D-11). |
| `system_name_immutable` | 422 | `field` (always `"name"`) | CAT-2 attempted a `name` change while `is_system = true` (D-11). Distinct from `field_immutable` above — this is a rule about *which department* (`is_system=true`), not about which field was sent. |
| `optimistic_lock_conflict` | 409 | `record_version` (int, top-level problem member since v1.64; also in `detail` as `(current record_version: N)`) | CAT-2/CAT-5/CAT-5a's `record_version` did not match the current row. `record_version` carries the row's actual current value (for CAT-5a, the trial-profile row's own version), so a client can retry without a second round-trip. |
| `duplicate_code` | 409 | — | CAT-1's `code` already exists on another `departments` row (unique violation on `uq_departments_code`, D-10). |
| `db_unavailable` | 503 | — | A Postgres availability failure — SQLSTATE class `08`/`53` via `pgcommon.IsConnectionException`/`IsInsufficientResources`, class `57`/`58` via `isOperatorOrSystemErrorSQLState` (`pgcommon.IsOperatorIntervention`/`IsQueryCanceled`/`IsSystemError`), and `55P03` lock timeout via `pgcommon.IsLockNotAvailable`. `wrapConnErr` remaps these to `domain.ErrDBUnavailable` before they reach HTTP; `HandleError` still classifies a leaked PgError the same way without importing `pgconn`. |
| `dependency_unavailable` | 503 | — | A database error that isn't a recognized SQL-protocol error, a `DomainError`, `pgx.ErrNoRows`, or a context cancellation — a catch-all for "something else broke the DB connection" (`wrapConnErr`, `internal/adapter/outbound/postgres/db.go`). |
| `catalog_unavailable` | 503 | — | Emitted by a **consumer** (Core, Group Mapping), not this service — included here because it is the direct downstream consequence of this service's own unavailability coinciding with an empty primary-and-stale-if-error cache (§9.3); a reader of this appendix should not expect to see it in this service's own logs. |
| `method_not_allowed` | 405 | — | `DELETE /api/v1/operator/departments/:id` (CAT-3) — hard-blocked by design, no department is ever physically deletable (D-4). *(Broadened v1.23: the identical code/status is also emitted generically by the router's top-level `NoMethod` handler for any route hit with a disallowed verb, not only CAT-3 — same wire shape, wider trigger surface than previously documented.)* |

A code's `WithDetails` call is used for two distinct purposes that must not be confused: (1) attaching a genuine extra field (the "Extra field(s)" column above), or (2) overriding the generic `error`/`code` sentinel to a more specific sub-code (`invalid_uuid` over `validation_error`, `duplicate_code` over `conflict` — CAT-D9) with no extra field beyond that. `no_mutable_field` does the latter, but redundantly — `domain.ErrNoMutableField`'s own `.Code` already reads `no_mutable_field`, so its `WithDetails({"code": "no_mutable_field"})` call overrides `code` to the value it already had. Harmless (verified: `errorResponseWithDetails`'s merge is idempotent for an unchanged value) but not doing anything either — noted here rather than silently left unexplained, since a reader diffing this against the other sub-code sites would otherwise wonder why.

This table was missing `duplicate_code` as of v1.3, and — discovered in a later reconciliation pass — six more real, client-facing codes (`validation_error`, `invalid_uuid`, `missing_identity_headers`, `insufficient_role`, `db_unavailable`, `dependency_unavailable`) that `domainErrorStatus` (`internal/adapter/inbound/http/middleware.go`) has mapped all along; this table's own closing claim to be "a single consolidated lookup" wasn't true until now. One declared sentinel is deliberately **not** listed here: `cache_unavailable` is defined in `internal/core/domain/errors.go` and status-mapped in `domainErrorStatus`, but no code path in this service ever constructs it — cache failures are advisory (CAT-FAIL-1) and fall through to Postgres silently, never surfacing as a client-facing error, so including it here would misrepresent it as reachable. **Correction (v1.23):** that last sentence was itself wrong — this table was still missing two real, reachable codes, `unsupported_media_type` (415) and `request_entity_too_large` (413), both added above. No other error code in this table has drifted from what this document's endpoint catalogue (§5.3) and failure matrix (§9.3) already state.

Every code in this table sets the response body's `error` and `code` fields to the same value. `duplicate_code` (and `invalid_uuid`, `parseUUIDParam`'s own validation code, not listed here since it's a shared helper rather than an endpoint-specific error) briefly did not: a handler attaches a more specific sub-code via `WithDetails({"code": ...})` on top of a generic sentinel (`conflict`, `validation_error`), and the shared error-envelope builder (`errorResponseWithDetails`) previously set `error` from the sentinel before that override was merged, never revisiting it — so `error` stayed on the generic sentinel while `code` carried the specific one. Fixed by having `errorResponseWithDetails` re-sync `error` to the final, post-override `code` (`internal/adapter/inbound/http/middleware.go`), so every sub-code, present or future, inherits the guarantee rather than needing a per-call-site fix. See resolved decision **CAT-D9** (§16).

*(Residual documentation note, v1.24, updated v1.32: `router.go`'s body-cap check carries a code comment citing "LLD §20" — this document's error-taxonomy section number under the pre-v1.24 numbering scheme; two structural realignments later (v1.24 to the `iam-lld-user-profile.md` template, v1.32 to the `iam-lld-org-membership-service.md` template) this section is now §17. Left as-is since fixing it is a code-comment change, out of scope for a markdown-only revision; noted here so the citation isn't mistaken for a fresh discrepancy by a future reconciliation pass.)*

---

## 18. Integration Details

This service is a leaf on the request path (§3): no request it serves waits on a call to any other IAM service (§9.3). Its one outbound call, AL-5 (v1.40), is made only by `platform-audit`'s background Runner (§7.6.1); since v1.58 there is no outbound client port in this service's core. Its request-path integration surface is therefore entirely **inbound**: three consumers call it — Core and Group Mapping to populate their own local caches, and (since v1.41) the Audit Log Service for CAT-I2's `audit_query_window_days`. §18.3 covers both Audit Log edges; §18.4 collates every edge in one dependency table, mirroring how `iam-lld-org-membership-service.md`'s own §18 is organized.

### 18.1 Integration with `iam-org-membership` (Core)

| Direction | Mechanism | Description |
|---|---|---|
| Core → This | HTTP `GET /api/v1/internal/plans` (CAT-I2) | `planDefaults(plan)` source for Core's I-8 effective-feature merge (§4.6); populated into `om:plans` on a cache miss (600 s TTL, §6.1) |
| Core → This | HTTP `GET /api/v1/internal/departments` (CAT-I1) | Department-catalog validity check for Core's `tenant_departments`/`dept_memberships` write paths, replacing the FKs (`fk_td_department`, `fk_dm_department`) Core lost when these tables physically moved out (§4.7, §19.2); populated into `om:departments` on a miss |

Core is a **read-through client**, not a caller of this service's raw HTTP client from its own use-case code directly — Core's own `port.CatalogAdminClient` is wrapped one layer in by a `service.CatalogService` that adds Core's primary/stale-if-error cache tiers (§6.3) before any business logic ever sees a `Department`/`Plan` value. Neither CAT-I1 nor CAT-I2 sits on Core's I-8 hot-path read (§6.2, §21.1) — `om:plans` is consulted at the projection layer, and `om:departments` gates admin/JIT writes only, never an authorization decision.

### 18.2 Integration with `iam-group-mapping`

| Direction | Mechanism | Description |
|---|---|---|
| Group Mapping → This | HTTP `GET /api/v1/internal/departments` (CAT-I1) | Department-catalog validity for Group Mapping's own department-to-group resolution writes, replacing the FK (`fk_gdm_department`) it lost on the same physical split (§4.7); populated into `gm:departments` on a miss (600 s TTL, §6.1) |

Group Mapping is a Wave-2 service under the same ADR-0007 decomposition as this one (§1) — it shares CAT-I1 with Core rather than needing a separate endpoint, since both consumers want the identical full-catalog snapshot (§5.4).

### 18.3 Integration with the Audit Log Service

| Direction | Mechanism | Description |
|---|---|---|
| Audit Log → This | HTTP `GET /api/v1/internal/plans` (CAT-I2), as `iam-system` | Source of the plan→query-window map (`audit_query_window_days`, CAT-D15, v1.41), which Audit Log caches on its side (Audit LLD AL-D6) to gate how far back a tenant admin may query. An additive field on CAT-I2's existing shape (CAT-D15). **Adopted by Audit Log as AL-D15** (rev 0.17; was AL-Q18). It polls CAT-I2 every 600 s (`CATALOG_PLANS_POLL_INTERVAL`, the same cadence as Core's `om:plans`), uses `record_versions` for cheap staleness checks, and resolves `query_window_days` at query time from the tenant's stored `plan_code`, so a CAT-5 edit reaches every tenant on that plan. Its failure posture is stale-if-error, so a Catalog outage never shrinks a tenant's window to the default. CAT-5 writes now publish `PlanCatalogChanged` (§7.2), but Audit Log's own poll is still the reliable path since the SNS event is advisory and fire-and-forget. Audit Log is deployed in this service's own namespace, which the existing same-namespace ingress rule already admits (§10); no NetworkPolicy change is needed. |
| Entitlements → This | HTTP `GET /api/v1/internal/plans` (CAT-I2 — bulk cache-prime) and `GET /api/v1/internal/plans/:code` (CAT-I2a — single cache-miss refresh, v1.61), as **`commercial-system`** (UUID `00000000-0000-0000-0000-0000000000c1`, CD-19, v1.49/v1.61) | Source of the tier-wide quota baseline (`llm_token_quota_monthly`, `api_request_budget_monthly`, `api_rate_limit_rps`, `workflow_template_limit`, `tender_limit`, CD-16), `model_tier` (CD-41, v1.50), `feature_set` grants including `dedicated_workflow_queue` (CD-28), and all other plan fields. Entitlements reads CAT-I2 to populate its plan catalog cache, invalidated by `PlanCatalogChanged` on `catalog-entitlements-q` with a TTL backstop; it calls CAT-I2a on individual cache-miss (`CatalogService.RefreshPlan`). `model_tier` is consumed by Entitlements and rendered into the Model Gateway allow-list; the list of models per tier is owned by the LLM team. **Call pattern:** `x-user-id: commercial-system`, `x-tenant-id: <any well-formed UUID>`, `x-tenant-roles: commercial-system`. NOT admitted on any other route (CAT-I1, CAT-4, CAT-5, operator/public routes all return `403`). NetworkPolicy: ingress from namespace `commercial` with pod label `app.kubernetes.io/name=commercial-entitlements` (the server) or `app.kubernetes.io/name=commercial-entitlements-reconciler` (the hourly `catalog-refresh` CronJob's Job pods, which read CAT-I2 and CAT-I2a under the same ServiceAccount; v1.63, Helm `commercialCallers.podSelectors`). Istio mTLS principal: `<trustDomain>/ns/commercial/sa/commercial-entitlements`; AuthorizationPolicy paths: `["/api/v1/internal/plans", "/api/v1/internal/plans/*"]`. |
| This → Audit Log | HTTP `POST /api/v1/internal/audit-entries` (AL-5), as `iam-system` with `x-tenant-id` = `audit.PlatformTenantID` (`00000000-0000-0000-0000-0000000000b1`) | Durable delivery of the CAT-1/CAT-2/CAT-5/CAT-5a audit entries (`config.department.created`/`config.department.updated`/`config.plan.updated`/`config.plan.trial_profile.updated` — the last deploy-ahead: it waits as `skew` until Audit Log adds it to its taxonomy) from `pending_audit_entries` by `platform-audit`'s background Runner (§7.6.1, CAT-D14). Never on a request path; off until `AUDIT_LOG_BASE_URL` is set (required outside dev, §12). |

This is the only IAM service this one calls (the SNS publish and the startup Glue lookup go to AWS, §7.2). The call is fire-and-retry from a durable buffer, so an Audit Log outage delays entries and never affects a write (AUDIT-CALLER-1, §9.3). Audit Log's own posture when CAT-I2 is unavailable is its concern and is not specified here.

### 18.4 Dependency table

Every synchronous edge this service participates in, with its latency budget and failure posture — one row per consumer, since no consumer's call sits on a request path either side treats as latency-critical:

| Contract | Caller → Callee | Path | Latency budget (p99) | Posture on failure | Ref |
|---|---|---|---|---|---|
| `GET /api/v1/internal/plans` (CAT-I2) | Core → This | §18.1 | ≤30 ms | Cache-miss only; warm cache → zero impact on Core; cold + this service down → Core serves `om:plans:stale` (24 h ceiling) | §5.4, §6.3, §9.3 |
| `GET /api/v1/internal/departments` (CAT-I1) | Core → This | §18.1 | ≤30 ms | Cache-miss only; gates Core's admin/JIT writes, never I-8 | §5.4, §9.3 |
| `GET /api/v1/internal/departments` (CAT-I1) | Group Mapping → This | §18.2 | ≤30 ms | Cache-miss only; gates Group Mapping's own JIT writes | §5.4, §9.3 |
| `GET /api/v1/internal/plans` (CAT-I2) | Audit Log → This | §18.3 | ≤30 ms | Audit Log's side (cached map, AL-D6); not specified in this document | §5.4, CAT-D15 |

**Outbound, this service has one edge: Audit Log AL-5** (`POST /api/v1/internal/audit-entries`, v1.40, §7.6.1, §18.3). It is called only by `platform-audit`'s background Runner, never on a request path, with a per-request `AUDIT_LOG_TIMEOUT` (5 s) rather than a latency budget, and its failure posture is the §9.3 rows (writes are unaffected; entries wait durably). Its one published event (`DepartmentCatalogChanged`, §7.2) is fire-and-forget SNS, not a synchronous edge. Every row above is this service acting as **callee**; the failure posture each row states is the caller's, not this service's own (this service's own posture as a callee is §9.3's dependency failure matrix, not duplicated here).

---

## 19. Migration Strategy

See Document 1 §11 (Wave 1) for the cross-service sequencing. This section is the table/endpoint-level detail.

**Status: complete.** All four steps below have executed against `iam-org-membership` (Core). Verified directly against Core's shipped code, not inferred: Core's `cmd/server/main.go` states outright that "migration-runbook Phase 4 (LLD §16 step 4) completed the cutover — catalog-admin-config is now the sole writer too; O-1/O-2/O-3/O-5/O-6 and the local departments/plans tables have been removed from this service entirely"; Core's migration `000013_drop_catalog_tables.up.sql` physically drops both tables and their four FKs; `operator_service.go` retains only O-4/O-7 (`SetFeatureFlags`/`ReassignOwner`) — O-1/O-2/O-3/O-5/O-6 are gone, not merely disabled; no `department_repository.go`/`plan_repository.go` exist anywhere in Core's outbound/postgres. This document previously described the plan below in the future tense ("Phases 2 through 7 have not been executed... this service is not yet receiving production traffic") — that was stale as of the check that produced this revision; corrected here (see revision history). The step-by-step plan is retained below as the historical record of what happened and in what order, not as a still-pending plan.

1. **Expand** — done. `catalog_admin` database created; `departments`/`plans` tables created per §4 (byte-identical to the O&M LLD's shape); Core's rows exported/replicated in. Core's own tables, triggers, and O-1/O-2/O-3/O-5/O-6 handlers remained fully live and authoritative throughout this step, as designed.
2. **Cut over reads** — done. Core's `om:plans`/`om:departments` cache-population code now calls CAT-I2/CAT-I1 instead of a local `SELECT` — the behavior-preserving change this step called for (same cached value, new origin).
3. **Cut over writes** — done. This service became writer of record for both tables; Core's O-1/O-2/O-3/O-5/O-6 handlers went through the documented `410 Gone` soak (no trace of a 410-returning handler remains in Core's current code, confirming the soak period already ran to completion and those handlers were subsequently removed in step 4, not merely left disabled).
4. **Contract** — done.
   - `fk_tenants_plan`, `fk_td_department`, `fk_gdm_department` were converted from DB FKs to application-level checks against the `om:departments`/`gm:departments`/`om:plans` caches described in §6, before the table drop, per ADR-0007's ordering.
   - The `410`-returning O-1/O-2/O-3/O-5/O-6 handlers were removed from Core entirely; `departments`/`plans` were dropped from Core's schema (Core's migration `000013_drop_catalog_tables.up.sql`).
   - Retired IDs (O-1, O-2, O-3, O-5, O-6) were not reused in Core's catalogue, per the I-6/I-7 quota-retirement precedent.

**This service is now Core's sole system of record for both tables, with no fallback on Core's side.** Core's own local `departments`/`plans` tables no longer exist — a `CatalogAdminClient` HTTP call failure coinciding with an empty or expired `om:departments`/`om:plans` cache (past the 24 h stale-if-error ceiling, §6) is now a hard failure for every department/plan-dependent write in Core, not a degraded-but-functional one. This is exactly the failure mode §9's failure matrix already describes (CAT-FAIL-2's "at worst, a stale answer" framing still holds *while the cache has anything in it at all*) — it just was not, until this correction, described as a **live, current** operational fact rather than a hypothetical future state. Rollback past this point requires restoring Core's tables from the pre-drop snapshot/replication stream and replaying any Catalog-Service-only writes since cutover — reversibility ended when step 4 executed, matching the plan's own original rollback note below.

**Rollback (historical note, retained for accuracy — no longer an available option):** the plan called for this to stay reversible through the end of step 3 by repointing tooling and cache-population code back at Core (which had live tables and handlers until step 4). Once step 4 executed, rollback requires restoring Core's tables from the pre-drop snapshot/replication stream and replaying any Catalog-Service-only writes since cutover — a real operation, not a config repoint, if it's ever actually needed.

### Backward-compatibility plan (per extracted table)

| Table | New system of record | Read path | Write path | Migration strategy | Backward-compat plan |
|---|---|---|---|---|---|
| `departments` | Catalog Service | CAT-6/CAT-7 (public), CAT-I1 (internal bulk) | CAT-1/CAT-2 (`platform_operator`) | Logical replication → dual-write-free cutover (read cutover before write cutover) → `410` soak → drop | Public shape of `GET /api/v1/departments[/:id]` is byte-identical before/after; only the serving process changes. `tenant_departments`/`group_dept_mappings` FKs degrade gracefully to cached app-level checks with a documented staleness bound. |
| `plans` | Catalog Service | CAT-4 (operator), CAT-I2 (internal bulk) | CAT-5 (`platform_operator`, PATCH-only) | Same shape as `departments` | `GET /api/v1/operator/plans[/:code]` shape unchanged; `planDefaults(plan)` output is byte-identical at cutover (same seeded values, same merge rule, PLAN-6 untouched) |

### 19.1 Migration invariants

- **Forward-only, additive.** Matches MIG-1 in the source LLD: a destructive change (the eventual `DROP TABLE departments/plans` from Core in step 4) is performed only after the corresponding read/write cutover has fully soaked — never in the same release that introduces the new schema.
- **RLS posture never regresses.** Neither table carries RLS today (§4.3, §10) and none is added — there is no RLS-enabling migration step to get wrong here, unlike every RLS-scoped table in the source LLD.
- **No blanket cross-tenant writes** — moot for this service (neither table has a `tenant_id`), stated here only for parity with the source LLD's migration-invariant set, so a reader auditing this document against that convention finds an explicit "not applicable" rather than a silent gap.
- **`platform_operator` write-gating is a service-layer check, not a migration concern** — no migration in this plan grants or revokes a DB role privilege that changes who may write; §10's role check is unaffected by any step below.

### 19.2 Zero-downtime requirements

Every step in the four-stage plan above is designed to run against a live, traffic-serving system: **Expand** stands up a second, independent system of record without touching Core's live tables; **Cut over reads** and **Cut over writes** are each a single, reversible repoint (tooling/cache-population code, then the writer of record) with no schema lock on either side; **Contract** is the only irreversible step, and it is explicitly sequenced last, after a soak period. No step requires a maintenance window — a property inherited directly from the source LLD's own backward-compatible-rollout, no-blocking-rewrites discipline (MIG-6/MIG-7), applied here at the service-extraction level rather than the single-schema-migration level those invariants were originally written for.

### 19.3 Backward compatibility rules

- **The public read shape is byte-identical across the cutover.** `GET /api/v1/departments[/:id]`'s response shape does not change at any step above — only the process serving it does. Any caller that never re-deploys during the cutover continues to function unmodified.
- **A caller that misses the write cutover fails loudly, not silently.** Core's O-1/O-2/O-3/O-5/O-6 handlers return `410 Gone` for one release (step 3) before removal — the same convention the source LLD uses for its own I-6/I-7 quota-endpoint retirement — rather than being deleted outright, which would otherwise surface as an opaque `404` indistinguishable from a typo'd path.
- **The FK-to-app-check conversion (step 4) is sequenced before, never after, the table drop** — an application-level check against a stale or not-yet-populated cache is a safer failure mode (§9) than a table that no longer exists underneath a live FK.

### 19.4 Maintenance jobs

None. Unlike a service with ledger/history tables (idempotency logs, operation-history rows, event-processing ledgers), this service's catalog tables are the live `departments`/`plans` catalogs themselves, and its one other table, `pending_audit_entries` (v1.40), empties itself: `platform-audit`'s in-pod Runner deletes each row as Audit Log accepts it (§7.6.1). There is no operational-diagnostic data here that accumulates and needs a retention/pruning job. The exceptions are rows parked `failed`, which are kept on purpose for `audit-admin` replay and alarmed on (§11.5, §20.6), and rows that build up while delivery is off. Neither is pruned automatically, since pruning would silently drop audit records; only rows an operator has already discarded or resolved (`disposed`) are purged, after `AUDIT_DISPOSED_RETENTION` (§15.4). Beyond that, the only "housekeeping" this service ran was the one-time Wave-1 migration above.

### 19.5 Historical runbook procedures (closed)

Both procedures below applied only during the Wave-1 cutover window and are retained solely as the historical record of what recovery looked like before the Contract step described earlier in this section executed — neither is a currently executable runbook, since the state each one assumes (Core's pre-Contract handlers/tables still live) no longer exists.

**Recovering a stalled `410 Gone` migration soak (closed).** Trigger (historical): the §11.5 "`410 Gone` traffic on the pre-drop retirement routes" alert firing repeatedly past the agreed soak duration (**CAT-Q2**, §16). Procedure (historical): (1) inspect the `410` traffic's source (request logs/tracing, §11.3) to identify the caller that missed the tooling cutover in step 2 above; (2) confirm with that caller's owning team whether it is a known, in-progress migration or a genuinely missed one; (3) if missed, repoint that caller at the new CAT-1 through CAT-7 endpoints and confirm `410` traffic drops to zero before re-evaluating the soak's exit criterion; (4) do not proceed to the Contract step while any `410` traffic remains, regardless of how long the soak has already run. This runbook's window has closed: the Contract step has completed and the `410`-returning routes it would have monitored no longer exist in Core at all (removed, not merely retired) — the alert this runbook's trigger names is itself labeled "moot" in §11.5, for the same reason.

**Rolling back a Wave-1 cutover before the Contract step (closed).** Trigger (historical): a defect discovered in Catalog Service's own behavior after the read or write cutover (steps 2–3 above) but before the Contract step (step 4) had run. Procedure (historical): (1) repoint operator tooling and Core's/Group Mapping's cache-population code back at Core's original endpoints/tables, which remained live and authoritative until Contract ran (the rollback note above); (2) confirm Core's O-1/O-2/O-3/O-5/O-6 handlers were still serving correctly (they only returned `410` post-write-cutover, never removed before Contract); (3) file the defect against this service before attempting cutover again. This rollback path no longer exists: the Contract step has already executed (Core's tables and pre-Contract handlers are gone) — recovery today is via the actual (heavier) post-Contract path described in the rollback note above, restoring Core's tables from the pre-drop snapshot/replication stream and replaying any Catalog-Service-only writes since cutover.

---

## 20. Operational Considerations

Per-alert triage (every alert in `deploy/monitoring/` and the Helm `PrometheusRule`) is in `docs/observability/runbooks.md`, which each alert's `runbook` annotation points to; the subsections below hold the longer procedures those entries refer to.

### 20.1 Cache and dependency health

This service's own health surface is `/healthz` (liveness, `gincommon.HealthHandler()`) and `/readyz` (readiness — checks Postgres **and** Valkey independently, **CAT-D11**, §16). A `/readyz` failure pulls a pod out of load-balancer rotation even when only Valkey is down, so a sustained `IAMCatalogAdminDown` firing (§11.5) should be triaged by checking both dependencies separately, not assumed to be a Postgres outage by default.

### 20.2 Consumer cache-staleness monitoring

This service does not itself observe `om:departments`/`om:plans`/`gm:departments` cache-miss rates or stale-if-error activation counts — those metrics live in Core's and Group Mapping's own monitoring (§11.2, §11.4's "Consumer Health" panel). Operationally this means a Catalog Service outage can look entirely healthy from this service's own dashboards while a consumer is already degraded onto its stale-if-error fallback (§6.3) — cross-check the consumer-side panel before declaring "all clear" on a reported downstream symptom.

### 20.3 Forcing a consumer cache refresh ahead of its TTL

Trigger: an operator needs a department retirement or a plan-tier edit to take effect for Core/Group Mapping sooner than the 600 s TTL (or the 24 h stale-if-error ceiling) documented in §6/CAT-D7. Procedure: (1) confirm this is genuinely time-sensitive — most retirements are planned and can tolerate the documented window (§6's own guidance); (2) if not, coordinate directly with the Core/Group Mapping on-call to manually evict the specific `om:departments`/`om:plans`/`gm:departments` key via their own operational tooling — this service has no push-invalidation mechanism of its own to do this remotely (CAT-D3, deferred); (3) document the manual evict in the change log, since it is an out-of-band operation this document's normal design does not otherwise require.

### 20.4 Optimistic-lock conflict rate

A sustained nonzero `iam_catalog_admin_optimistic_lock_conflicts_total` rate (§11.2, §11.5's `IAMCatalogAdminOptimisticLockConflicts` alert) is itself diagnostic of a caller retry-storm or a tooling bug, not expected contention — this service's writes are rare enough by design (§2, §9.1) that any sustained conflict rate warrants investigating the calling tool before assuming it reflects normal traffic.

### 20.5 Catalog database credential rotation

This service has no third-party credential (§12) — only connection-string secrets: `DATABASE_URL`, `MIGRATION_DATABASE_URL`, and `VALKEY_URL`. Rotation follows the platform's standard External Secrets Operator rotation hook identically to every sibling service; no service-specific runbook step exists beyond confirming (via §11.4's dashboards) at least one successful query using the new Postgres credential, plus — for `VALKEY_URL` specifically — a `cat:departments`/`cat:plans` cache-hit-ratio panel (§11.2's PromQL derivation) returning non-zero shortly after rotation, before considering rotation complete.

### 20.6 Audit delivery (v1.40)

The service-specific procedures live in the alert runbooks under platform-audit's alert names (v1.60): [`PlatformAuditEntriesParked`](../observability/runbooks.md#platformauditentriesparked-this-service) (parked `failed` rows) and [`PlatformAuditDeliveryStalled`](../observability/runbooks.md#platformauditdeliverystalled--delivery-disabled-this-service) (delivery off, or Audit Log unreachable). Parked and waiting rows are handled with the binary's operator tool, never raw SQL: `catalog-admin-config audit-admin list` / `list-waiting` to read them, then `requeue` (replay under the same `Idempotency-Key`, so an entry Audit Log already holds is not duplicated), `discard` (give up; the row is kept as `disposed` until `AUDIT_DISPOSED_RETENTION`) or `resolve` (recorded out of band). The three writes need `-operator <your-user-uuid>`, `-reason` (no personal data) and at least one selector (`-id`, `-entry-type`, `-last-outcome` or `-failed-before`); `discard`/`resolve -waiting` are refused only while the compatibility trigger exists (after a `ReinstallCompat` rollback).

---

## 21. Performance Considerations

### 21.1 Internal bulk-read endpoints (CAT-I1, CAT-I2)

≤30 ms p99 for both `GET /api/v1/internal/departments` and `GET /api/v1/internal/plans` (§5.4) — a small payload (the department catalog is "a few dozen rows"; the plan catalog is fixed at three tiers), a single unindexed `SELECT *` with no joins, and, in steady state, a `cat:departments`/`cat:plans` cache hit (§6.1) rather than a Postgres round trip at all.

### 21.2 Public and operator read endpoints (CAT-4, CAT-6, CAT-7)

15 ms p99 on a `cat:departments`/`cat:plans` cache hit, 40 ms p99 on a miss (§11.1) — CAT-6/CAT-7's `active_only` filter and single-ID lookup are both applied in-memory, after the cache read (§8.4.6, §8.4.7), so neither adds a second query.

### 21.3 Write endpoints (CAT-1, CAT-2, CAT-5)

100 ms p99 (§11.1) — one business row in one table (`RunInTx`, §9.2) with no downstream synchronous call (this service's request-path leaf property, §3; AL-5 delivery is background-only, §7.6.1). Since v1.40 the transaction is short but multi-statement: CAT-2/CAT-5 take a `SELECT … FOR UPDATE` pre-image lock, then run the version-checked `UPDATE`, then insert one `pending_audit_entries` row, and CAT-1 runs its `INSERT` and then the audit insert. The only serialization this adds is between concurrent writes to the *same* catalog row, which are rare by design (§9.1) and would conflict on `record_version` anyway.

### 21.4 No hot path, no sharding

Unlike every tenant-scoped IAM service, this service has no per-tenant hot path to protect and nothing to shard — neither table carries a `tenant_id` (§2.2), so there is no per-tenant connection multiplexing, no per-tenant cache-key fan-out, and no risk of one tenant's traffic pattern degrading another's. §13.3's scaling-trigger table already frames this as "the simplest scaling story in the IAM stack"; this subsection restates the same fact in performance terms rather than operational ones.

### 21.5 Cache sizing

`cat:departments`/`cat:plans`'s 60 s TTL (§6.1) is deliberately short relative to `om:*`/`gm:*`'s 600 s, because this service's own database is the actual source of truth and the local cache exists mainly to shield read replicas from CAT-6/CAT-7 traffic (§6.1) — not to bound propagation delay the way the consumer-side caches do (§6.2). A wider `cat:*` TTL would not meaningfully reduce Postgres load further at this service's read volume (§2), so 60 s is sized to "shield the DB," not to minimize hit-ratio-driven latency.

---

*End of document. This LLD refines Document 1 (`01-hld-delta-decomposition.md`) and `org_membership_lld_5.md`'s `departments`/`plans` sections, and is the input to implementation of the `iam-catalog-admin` service. §1.1 records where each source document is refined; §16 tracks every remaining open item.*

---

## Appendix — Compatibility Gap Fixes (2026-09-15)

Cross-service compatibility audit against `iam-org-membership` identified and resolved the following issues in this service.

### Fix 1 — `DepartmentResponse.ID` Type Inconsistency (Gap 10)

**Problem:** `DepartmentResponse.ID` was declared as Go `string` type in `dto.go`. org_membership's catalogadmin client decoded it into `uuid.UUID`. The wire format was always a valid UUID string so decoding worked, but the Go type mismatch was confusing and fragile — if a non-UUID value ever appeared in the field, org_membership would fail to decode the entire response.

**Fix:** Changed `DepartmentResponse.ID` from `string` to `uuid.UUID`. `uuid.UUID` marshals to the same string format — no wire format change, no consumer update required.

**Files changed:**
- `internal/adapter/inbound/http/dto.go` — `ID string` → `ID uuid.UUID`; `import "github.com/google/uuid"` added
- `internal/adapter/inbound/http/department_handler.go` — `departmentToResponse` changed from `d.ID.String()` to `d.ID`

---

### Fix 2 — Tracing Verified Working (Gap 13)

**Problem:** There was a concern that org_membership's outbound HTTP calls to this service did not propagate the W3C `traceparent` header, breaking distributed traces.

**Result:** Verified that org_membership's `httpx.NewClient` uses `otelhttp.NewTransport` which automatically injects `traceparent`. This service receives it via `gincommon.ObservabilityMiddlewares`. The full trace chain is intact — no code change was required.

**Files changed:**
- `cmd/catalog-admin-config/main.go` — added confirming comment at `gincommon.InitTracingFromEnv()` call (since v1.54 the call is `gincommon.InitTracingWithConfig`, with the same identity as the metrics; the comment moved with it)

---

### Fix 3 — `DepartmentCatalogChanged` Event Architecture (Gap 12)

**Problem:** When an operator creates, renames, or retires a department, consumers (org_membership, group_mapping) do not learn about the change until their local caches expire — up to 11 minutes (60s cat:departments TTL + 600s consumer TTL chain).

**TL Decision:** Add a `DepartmentCatalogChanged` event published after every successful CAT-1 or CAT-2 write.

**What was implemented:** A clean port-and-adapter architecture without requiring `platform-events` or AWS SDK immediately. `NoopEventNotifier` is the default (zero deps). Swap for `SNSEventNotifier` once infra provisions the SNS topic.

**Files added:**
- `internal/core/port/event_notifier.go` — `EventNotifier` port + `DepartmentChangeType` enum (`created`, `renamed`, `retired`)
- `internal/adapter/outbound/events/noop_notifier.go` — default no-op implementation
- `internal/adapter/outbound/events/sns_notifier.go` — `SNSEventNotifier`: publishes CloudEvents 1.0 envelope to SNS with `EventType: DepartmentCatalogChanged` MessageAttribute; uses `snsPublisher` interface for testability; fail-open (publish error never fails the write)
- `internal/adapter/outbound/events/sns_notifier_test.go` — 4 tests: payload shape, all 3 change types, SNS error propagation, interface compliance
- `deploy/messaging/README.md` — full architecture diagram and status table
- `deploy/messaging/sns_infrastructure.tf.example` — Terraform for `iam-catalog-events` SNS + `catalog-orgm-q` / `catalog-groupmap-q` SQS queues

**Files changed:**
- `internal/core/service/department_service.go` — `WithEventNotifier()` setter + `notify()` helper called after `Create()` (DepartmentCreated) and `Patch()` (DepartmentRenamed / DepartmentRetired)
- `cmd/catalog-admin-config/main.go` — conditionally wires `SNSEventNotifier` when `CATALOG_SNS_TOPIC_ARN` is set; falls back to `NoopEventNotifier` with a warning log if init fails; `port` import added
- `go.mod` / `go.sum` — `github.com/aws/aws-sdk-go-v2/service/sns v1.47.0` added (+ config, credentials, imds transitive deps)

**Status:**

| What | Who | Status |
|------|-----|--------|
| `SNSEventNotifier` real implementation | Developer | ✅ Done — `internal/adapter/outbound/events/sns_notifier.go` |
| Apply `deploy/messaging/sns_infrastructure.tf.example` | Infra team | ✅ Done |
| Set `CATALOG_SNS_TOPIC_ARN` in Helm values | DevOps | ⚠️ Corrected in v1.37. `deploy/helm/values.yaml` never carried the key and the NetworkPolicy had no 443 egress, so the notifier could not be enabled in-cluster. Both are now in the chart (plus `GLUE_REGISTRY_NAME`, an IRSA note, and raw message delivery in the Terraform example). |
| Set `SQS_CATALOG_ORGM_QUEUE_URL` in org_membership | DevOps | ✅ Done |

---

### Fix 4 — `x-tenant-id: uuid.Nil` Explicitly Allowed on Internal Routes (Gap 11)

**Problem:** CAT-I1 and CAT-I2 are cross-tenant calls — org_membership has no real tenant to scope to. `IdentityBridgeMiddleware` requires a well-formed UUID in `x-tenant-id` on every route (platform-wide header contract). org_membership sends `uuid.Nil` (`00000000-0000-0000-0000-000000000000`) as a placeholder. This worked because `uuid.Nil` is a valid UUID format, but the intent was undocumented — a future `platform-gincommon` update rejecting `uuid.Nil` semantically would silently break all CAT-I1/CAT-I2 calls with 401.

**Fix:** Updated `IdentityBridgeMiddleware` to explicitly document and allow `uuid.Nil` on internal routes. The value is accepted (it parses as a valid UUID) and never read after parsing — the allowance is now stated in code comments rather than being an accidental side-effect of the UUID parser's behaviour.

**Files changed:**
- `internal/adapter/inbound/http/middleware.go` — added explicit comment permitting `uuid.Nil` on cross-tenant internal calls (CAT-I1/CAT-I2); documents the Gap-11 risk and the long-term platform fix (a `platform-gincommon` escape hatch for cross-tenant internal routes)
