# Changelog

All notable changes to `iam-catalog-admin` are documented here.

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

**This service has not yet been deployed to any environment** — `[Unreleased]` is pre-production
development history, not a release note for users of a running system. Kept brief; the full
rationale for any entry lives in `docs/lld/iam-lld-catalog-admin-config-service.md`'s revision
history (§ "Revision history").

---

## [Unreleased]

### Fixed — Cross-service compatibility audit (2026-12-23)

Fixes identified during compatibility audit against `iam-org-membership`,
`iam-group-mapping`, and `iam-realm-provisioner`:

- **`RoleCatalogChanged` payload:** Removed `omitempty` from `tenant_id` in
  `roleCatalogChangedData` (`sns_notifier.go`). Platform-default role changes now
  publish `"tenant_id": null` explicitly instead of omitting the field, allowing
  consumers to distinguish "platform default changed" from a malformed event.
  Consumers using `*string` or `*uuid.UUID` decode correctly; the JSON schema already
  declared `tenant_id` as `type ["string","null"]`.
- **Migration `000005_roles.up.sql`:** Platform-default role seed now uses fixed
  deterministic UUIDs (`00000001-0001-0001-0001-00000000000N`, N=1–6) instead of
  `gen_random_uuid()`. Stable across every environment; matches the fixed-UUID scheme
  already used by `iam-group-mapping/deploy/local/postgres-init/04-catalog-roles.sh`.
  Safe to change — the `:main` image predating migration 000005 was never deployed.
- **Messaging topology — `scripts/init-floci.sh`:** Added `catalog-groupmap-roles-q`
  + DLQ and `catalog-realm-q` + DLQ. Updated `catalog-orgm-q` subscription filter
  from `DepartmentCatalogChanged` only to all three event types
  (`DepartmentCatalogChanged`, `PlanCatalogChanged`, `RoleCatalogChanged`). Added
  subscriptions for the two new queues with `RoleCatalogChanged` filter. Summary
  counts updated: 8 queues (4 pairs), 4 subscriptions.
- **Messaging topology — `deploy/messaging/sns_infrastructure.tf.example`:** Same
  additions as `init-floci.sh` — two new queue pairs, two new subscriptions, two new
  queue policies, two new Terraform outputs (`catalog_groupmap_roles_q_url`,
  `catalog_realm_q_url`). All consumer queues now documented with correct event-type
  filter policies.
- **`deploy/messaging/README.md`:** Updated architecture diagram, status table, local
  dev resource table, and "What Infra Must Do" checklist to reflect the full 4-queue
  topology.
- **`sns_notifier.go` comment:** Corrected stale `catalog-orgm-plans-q` reference
  (never existed) to `catalog-orgm-q` — all three event types go to the same
  org-membership queue.

### Added — Company Defined Roles (ADR-0009 Option C, 2026-12-21)

Role catalog API and event pipeline implementing ADR-0009 "Company Defined Roles":

- **Database:** `roles` table (migration `000005_roles.up.sql`) with 6 seeded platform-default
  roles (`tenant_owner`, `tenant_admin`, `tender_admin`, `director`, `managing_director`,
  `member`) and tenant-custom role support. `name` immutable after creation (DB trigger).
  `member` is non-assignable (`is_assignable=false`).
- **API — tenant-facing:** `POST /api/v1/tenants/:id/roles` (CAT-R1 create),
  `GET /api/v1/tenants/:id/roles` (CAT-R2 list), `PATCH /api/v1/tenants/:id/roles/:role_id`
  (CAT-R3 update/retire), `DELETE … ` always 405 (CAT-R4). Requires `tenant_admin` or
  `tenant_owner` role with JWT tenant matching path.
- **API — internal mesh:** `GET /api/v1/internal/roles[/:role_id]` (CAT-I3, `iam-system` only).
  Returns platform defaults + optionally a tenant's custom roles.
- **Events:** `RoleCatalogChanged` published best-effort to `iam-catalog-events` SNS after every
  successful CAT-R1/CAT-R3 write, routed to `catalog-orgm-q` (iam-org-membership clears
  `om:roles`), `catalog-groupmap-roles-q` (iam-group-mapping clears `gm:roles`), and
  `catalog-realm-q` (iam-realm-provisioner updates Keycloak `requires-mfa` realm role).
- **Audit:** `config.role.created`, `config.role.updated`, `config.role.retired` entries
  enqueued in the same transaction as every write (platform-audit outbox, CAT-D14).
- **Observability:** SLO-4 (`/api/v1/tenants/*`, 100 ms, warning-only) added to
  `slo-rules.yml`; `IAMCatalogAdminInternalErrorRate` updated to include CAT-I3;
  `iam_catalog_admin_writes_total` pre-initialised for `roles/insert` and `roles/update`.

### Changed — Tender Service admitted on CAT-I1 (Gap 8, 2026-12-07)

`tender-service` (namespace `tender-app`) added to the NetworkPolicy `internalCallers` list so it
can reach `GET /api/v1/internal/departments` (CAT-I1). The `iam-system` role it carries satisfies
the existing route and role checks; this change opens the network/mesh path only.

- `deploy/helm/values.yaml`: new `internalCallers` entry with `podSelector: tender-service` and
  `namespaceSelector: tender-app`. No AuthorizationPolicy change — CAT-I1 has no Istio rule;
  enforcement is network policy + application layer only.

### Changed (2026-12-05 - dependency and image refresh)

- **Go dependencies** updated to the latest releases (`go get -u ./...`, `go mod tidy`); build, vet, lint and tests pass. Swagger and generated docs regenerated where the new versions changed their output.
- **Docker images** in `docker-compose.yml`, test containers, workflows and READMEs moved to the latest tags. PostgreSQL stays on `postgres:19-alpine` in every file. Postgres 18+ keeps its data under `/var/lib/postgresql`, so compose volume mounts use that path.
- No route, event or contract change.

### Added — `chat_integrations` plan grant (N-Q7 / Notification C-CAT-2, 2026-12-05)

Boolean `feature_set` key `chat_integrations` = `true` on starter, pro and enterprise (Slack/Teams on
every paid plan; trials are gated by Entitlements `state`, not this key). Seeded in `000001` for fresh
databases and applied idempotently to existing ones by `000004_chat_integrations` (000002/000003 are
skipped on purpose: they were applied in some environments before being folded into 000001). No API,
event or schema change; existing databases publish no event from the migration, so consumers see it
at their next cache refresh.

### Added — operator console contract: CAT-6a, machine-readable 409 version (OP-FE-Q10/Q12, 2026-12-04)

From the frontend hand-off `iam-operator-handoff.md`. No existing contract changed.

- **`GET /api/v1/operator/departments` (CAT-6a)**: CAT-6 is outside `/api/v1/operator/*`, the only prefix an operator token is admitted on, so the console could not list departments. Same `{items}` body, retired departments included (`active_only=true` optional), `record_version` per item, `platform_operator` only (service identities `403`). `DepartmentHandler.OperatorList`, route in `router.go`.
- **`409 optimistic_lock_conflict` carries `record_version` as a top-level problem member** (CAT-2, CAT-5, CAT-5a); the `detail` text is unchanged. The LLD §17 had described this field, but the RFC 9457 migration had left it only in `detail`.
- Tests (e2e): `TestOperatorListDepartments_IncludesRetiredWithRecordVersion`, `TestOperatorListDepartments_NonOperatorAndServiceIdentity_Returns403`, `TestPatchPlan_StaleVersion_409CarriesCurrentRecordVersion`; the CAT-2 and CAT-5a 409 tests assert the new member.
- Docs only: LLD v1.64 records that retirement does not cascade to tenants already using a department, and that operator writes are audited as `actor.type=user` under the platform-scope tenant (no tenant Owner sees them); CAT-5a's audit row added to §7.6.1. Swagger regenerated.

### Changed — Entitlements' `catalog-refresh` reconciler admitted by the NetworkPolicy (2026-11-29)

Entitlements PR #14 (option A) adds an hourly `catalog-refresh` CronJob. It reads CAT-I2, and CAT-I2a for each changed plan, then recomputes tenants. It is the backstop for a lost `PlanCatalogChanged`. Its Job pods are labelled `app.kubernetes.io/name: commercial-entitlements-reconciler`, so that they stay out of the Entitlements Service's selector. Without this change, Catalog's NetworkPolicy would have dropped their calls.

- `deploy/helm`: new `commercialCallers.podSelectors` (default: `commercial-entitlements` and `commercial-entitlements-reconciler`). The `commercial` ingress rule has one peer per entry, each requiring namespace `commercial` AND the pod label. The Istio AuthorizationPolicy is unchanged: both pod kinds run as the `commercial-entitlements` ServiceAccount.
- `.github/scripts/cd19-access-matrix.py`: requires both label sets in dev, staging and prod, and still fails on any other `commercial` pod labels.
- LLD v1.63, `.claude/operations.md`.

### Fixed — single-plan reads omitted `trial_profiles` (Entitlements hand-off CAT-1, 2026-11-29)

CAT-I2a (`GET /api/v1/internal/plans/:code`) and CAT-4 `GET /api/v1/operator/plans/:code` returned a plan without `trial_profiles`, although LLD v1.61 specifies CAT-I2a as "the same `PlanResponse` shape as one item in CAT-I2". Entitlements' `RefreshPlan` reads CAT-I2a, so after any refresh every default and `custom` trial tenant fell back to the paid plan's limits (unlimited on Enterprise). This blocked the trial commercial launch (Commercial HLD hand-off P-8).

- `internal/adapter/outbound/postgres/plan_repository.go`: `FindByCode` loads the plan's `plan_trial_profiles` rows in the same transaction as the plan row. The read goes through a new `trialProfilesFromTx`, which `planListFromTx` now uses too, so the single and bulk shapes cannot drift apart. No contract change: `trial_profiles` was already in `PlanResponse`.
- Tests: `TestPlanRepository_FindByCode_IncludesTrialProfiles` (all six ENT-D6 seed values, equal to `List`), `TestPlanRepository_FindByCode_TrialProfileQueryError` (postgres); `TestInternalPlanByCode_TrialProfilesSeededENTD6` (CAT-I2a against the seed and CAT-I2), `TestInternalPlanByCode_ReflectsTrialProfilePatch`, `TestGetPlan_TrialProfilesIncludedInResponse` (e2e).
- `TestMigrateSchema_PreConsolidationVersionFailsStartup` (postgres) pins hand-off CAT-3: a database stamped at the deleted version 2 or 3 fails startup with `ErrVersionNotInSource` and is never treated as up to date.
- Docs: stale `000002`/`000003` references after PR #36 removed from README ("Migration safety"), ARCHITECTURE, `migrate.go`, `.claude/CLAUDE.md`, `.claude/database.md` and LLD §3/§4.2/§4.4/§5.3/§5.4/§8.4.4/§10.3/§14.5 (§5.3 also corrects CAT-4's cache cell: `/:code` is not cache-fronted); LLD §4.2 now says the trial-profile rows are seeded with the ENT-D6 values, not NULL. LLD v1.62.

### Added — CAT-I2a: single-plan internal endpoint for Entitlements cache-miss refresh (2026-11-26)

Closes the compatibility gap identified in `catalog-gap-fix.md` GAP-1.

- **`GET /api/v1/internal/plans/:code` (CAT-I2a)** added to the internal mesh surface. Admitted to both `iam-system` and `commercial-system` (Entitlements, CD-19). `PlanService.GetByCode` already existed (CAT-4 operator route) — no service-layer change.
  - `internal/adapter/inbound/http/internal_handler.go`: `InternalHandler.PlanByCode` handler with defense-in-depth `requireInternalCaller` check; returns a `PlanResponse` matching the per-item shape inside the CAT-I2 bulk response.
  - `internal/adapter/inbound/http/router.go`: `GET /api/v1/internal/plans/:code` registered in the internal group alongside the existing `/plans` bulk route.
  - `internal/adapter/inbound/http/middleware.go`: `RequireInternalRole`'s `commercial-system` allow-list extended from `{"/api/v1/internal/plans"}` to `{"/api/v1/internal/plans", "/api/v1/internal/plans/:code"}` (without this the new route would have returned `403` to `commercial-system` despite the middleware admitting the bulk endpoint).
  - `deploy/helm/templates/authorizationpolicy.yaml`: Istio AuthorizationPolicy paths for both `commercial-entitlements` and `planReaders` extended from `["/api/v1/internal/plans"]` to `["/api/v1/internal/plans", "/api/v1/internal/plans/*"]` so the mesh layer does not block the `:code` variant.
  - `.github/scripts/cd19-access-matrix.py`: CD-19 matrix assertions updated to match the new two-path allow-list (`CAT_I2_PATH` → `CAT_I2_PATHS`).
  - `docs/swagger/`: regenerated (the new handler's Swagger annotation adds the route).
  - `test/e2e/internal_mesh_test.go`: 6 new CAT-I2a scenarios — auth gating (`iam-system` 200, `commercial-system` 200, operator 403), 404 on bogus code, all three tiers reachable by code, CD-16 quota fields present, response reflects a CAT-5 patch.
- **GAP-2 verified as already correct** — both `api/asyncapi.yaml` and `internal/adapter/outbound/events/schemas/plan_catalog_changed.json` already use `"code"` (not `"plan_code"`); no change needed.

### Fixed — PatchTrialProfile sent empty feature_set in PlanCatalogChanged (2026-11-23)

- **`PlanService.PatchTrialProfile` (CAT-5a) was calling `notify` with `nil` for `featureSet`**, causing every `PlanCatalogChanged` event emitted by a trial-profile PATCH to carry `feature_set: {}`. Core Org & Membership uses that payload to recompute trial tenants' effective `feature_flags` without a CAT-I2 round-trip (CD-28); an empty baseline would have stripped enterprise trial tenants of `dedicated_workflow_queue: true` and other plan baseline grants. Fixed by calling `s.repo.FindByCode` after the update and passing the plan's actual `feature_set` to `notify` — matching what `Patch` (CAT-5) already did.
- **`TestPlanService_PatchTrialProfile_EventCarriesPlanFeatureSet` added** (`test/unit/plan_service_extended_test.go`) with `planChangedCapture` notifier to guard the fix; seeds enterprise with `dedicated_workflow_queue: true` and asserts the event carries that map (CD-28).

### Changed — migrations consolidated to single file; plan_trial_profiles seeded (2026-11-23)

- **Migrations 000002 (`pending_audit_entries`) and 000003 (`plan_trial_profiles`) merged into `000001_init_schema`** — single consolidated migration for pre-production development. A fresh `make docker-up` now produces a fully-ready schema in one step. Down migration drops everything in dependency order.
- **`plan_trial_profiles` seeded with ENT-D6 approved values (CD-51)** in the consolidated INSERT (`trial_specific` and `reduced_plan` for all three plan tiers). `ON CONFLICT (plan_code, profile) DO NOTHING` keeps it idempotent. Field note: `tender_limit` in this service maps to `concurrent_tender_limit` in the Entitlements service (CD-16b).

### Changed — platform-audit release N+1, the contract; legacy audit metrics retired (2026-11-18)

No environment has run this service in production, so release N+1 follows release N without the usual wait (platform-audit LLD §19.3), and the compatibility period protects nothing.

- **`AdoptAuditOutbox` runs `auditoutbox.FinishAdoption` between `AdoptAsBuilt` and `ApplySchema`.** It drops release N's compatibility trigger, so a pre-library pod's insert is now refused. **Rollback to pre-library code needs `auditoutbox.ReinstallCompat` first.** `AdoptAsBuilt` stays: a fresh database gets the as-built shape from `000002_pending_audit_entries`, and `ApplySchema` refuses it unconverted; on a converted table it is a no-op.
- **Correction:** release N's README, `.claude/CLAUDE.md` and LLD v1.58 said this release removes the `AdoptAsBuilt` call. It cannot, for the reason above.
- **`audit-admin discard|resolve -waiting` now works** (release N refused it with `ErrAdoptionPending`).
- **Tests:** `TestAudit_AdoptedSchema` asserts the trigger is gone; `TestAudit_AsBuiltAdoption` runs release N's expand directly, then this release's `AdoptAuditOutbox` (old insert refused), `ReinstallCompat` (accepted again) and a further run (dropped again); `TestAudit_AdminTool` expects `discard -waiting` to succeed.
- **Legacy audit metrics and alerts removed:** `iam_catalog_admin_audit_delivery_total`, `iam_catalog_admin_pending_audit_entries` and `iam_catalog_admin_audit_delivery_enabled`, the Runner `Observer` that fed them (`legacyAuditMetrics`), and the `IAMCatalogAdminAuditEntriesRejected` / `IAMCatalogAdminAuditDeliveryStalled` alerts (raw rules and Helm `PrometheusRule`). The library's `platform_audit_*` metrics and `PlatformAudit*` alerts are the only signal; the runbook keeps this service's steps under `PlatformAuditEntriesParked` and `PlatformAuditDeliveryStalled`. `metric-registry.md` regenerated; the e2e binary test now expects `platform_audit_delivery_enabled`.

### Changed — platform-audit v0.1.2 (2026-11-18)

- **`platform-audit` and `cmd/audittypecheck` v0.1.1 → v0.1.2.** It pins iam-audit-log v0.2.0, whose taxonomy has CAT-5a's `config.plan.trial_profile.updated`. The type is no longer declared deploy-ahead: `audittest.PendingTypes` and `make audit-typecheck`'s `-pending` flag are removed, so `RequireKnownTypes` and the analyzer check it like the other three types. Docs and the go-live checklist now say Audit Log must be at least v0.2.0.

### Changed — platform-audit v0.1.1 (2026-11-18)

- **`platform-audit` and `cmd/audittypecheck` v0.1.0 → v0.1.1.** The PATCH fixes uuid array parameters on PgBouncer-mode pools, so `catalog-admin-config audit-admin`'s `-id`, `requeue`, `discard` and `resolve`, and the Runner's purge of disposed rows, work with `PG_BOUNCER_MODE=true` (this service's Helm default). The known-issue workaround is gone from the tool's help and the runbook; `TestAudit_AdminTool` now runs the binary in PgBouncer mode.
- **Docs brought in line with the platform-audit adoption** (`docs-consistency-reviewer`, new in `.claude/agents/`): `AUDIT_LOG_BASE_URL` is documented as required outside dev (the Helm values comment no longer suggests `""` in prod); the audit Runner's stop budget is 10–15 s (`auditStopTimeoutFor`) within the 55 s grace period; `config.FromLookup` (not `FromEnv`) named as the `AUDIT_*` validator; migration `000003` is `plan_trial_profiles` (`audit_query_window_days` is in `000001`); library versions and LLD revision updated across README, ARCHITECTURE, VERSIONING and `.claude/`; LLD body sections still describing the hand-rolled drainer rewritten (LLD v1.59). `metric-registry.md` now lists platform-audit's `platform_audit_*` metrics (`metrics-inventory.py` includes `platform-audit` among the libraries it reads).

### Changed — Audit Log delivery on platform-audit v0.1.0 (2026-11-18)

Adopts the shared `platform-audit` library in outbox mode (platform-audit `docs/guides/iam-adopters.md` §5.2, as-built adopter). Release N of the as-built conversion (the expand); release N+1 (contract) follows once N has run in production without rollback.

- **Schema:** `postgres.MigrateSchema` runs the domain migrations, then `AdoptAuditOutbox`: `auditoutbox.AdoptAsBuilt(AsBuiltCatalogAdmin)` converts `pending_audit_entries` in place (adds `tenant_id`, `idempotency_key` and the library's columns; backfills `tenant_id = …00b1` and `idempotency_key = id`; maps parked rows to `last_outcome` `invalid`/`rejected`) and installs a compatibility trigger so an old pod's inserts keep working during the rollout or a rollback; then `auditoutbox.ApplySchema` (held at library version 1 while the trigger exists). Both are idempotent and run at every startup on the migrator DSN.
- **Enqueue:** the department/plan repositories write through `auditoutbox.Enqueuer` in the same transaction as the write. Keys unchanged: `domain.AuditKey` (`uuidv5(table:id:record_version:updated_at)`) sent verbatim with `IDFromKey`, so old and new pods agree on `id` and `Idempotency-Key`. `tenant_id = audit.PlatformTenantID`, written at enqueue. An entry the library rejects is logged, counted (`platform_audit_invalid_entries_total`) and skipped without failing the write (PA-INV-1); any other database error still rolls the write back.
- **Delivery:** `auditoutbox.Runner` on the app pool (the table has no row security) replaces the hand-rolled drainer. New outcomes: 422 `UNKNOWN_ENTRY_TYPE` waits as `skew` and 401/403 waits as `not_admitted` (neither is parked); a retry budget (`AUDIT_DELIVERY_MAX_ATTEMPTS`, 50) parks rows after a long outage; parked rows are handled with `auditoutbox.Requeue`/`Discard`/`Resolve`. Startup fails on a malformed `AUDIT_*` value, an app role without `INSERT` (`CheckEnqueueAccess`) or a runner pool that cannot see every row.
- **Liveness:** `/healthz` fails when the Runner's heartbeat stalls (`Runner.Alive`); `/readyz` is unchanged. Shutdown stops the Runner after the API drain, alongside the metrics server, bounded by `AUDIT_LOG_TIMEOUT` + 5 s (10–15 s, `auditStopTimeoutFor`); `terminationGracePeriodSeconds` 50 → 55.
- **Config:** `AUDIT_PLATFORM_TENANT_ID` removed. `AUDIT_SOURCE_SERVICE` added (defaults to, and must equal, `iam-catalog-admin`). `AUDIT_DELIVERY_INTERVAL` must now be 1s–1m and `AUDIT_LOG_TIMEOUT` 1s–25s. Helm `serviceAccount.name` set explicitly to `iam-catalog-admin`, the principal Audit Log admits.
- **`AUDIT_LOG_BASE_URL` is required outside dev** (`validateRequiredEnv`): an empty value would start the Runner with delivery disabled. Dev/local/test keep allowing it.
- **Operator tool:** `catalog-admin-config audit-admin` (`list`, `list-waiting`, `requeue`, `discard`, `resolve`, `-waiting` for waiting rows) over the library's audited helpers, on the service's own pool configuration; `-operator`, `-reason` and a selector are required for changes. Runbook, legacy alert descriptions and `.claude` docs point at it instead of `auditoutbox.Requeue`. Known issue in platform-audit v0.1.0 (fixed in v0.1.1): `-id`, `requeue`, `discard` and `resolve` fail with `PG_BOUNCER_MODE=true`; until the upgrade, run them with `PG_BOUNCER_MODE=false` and a direct DSN. During release N, `-waiting` disposal is refused (`ErrAdoptionPending`).
- **Go-live and rollback checklist** in the README (admission and `ProbeAdmitted`, CAT-5a's type in Audit Log, migrator ownership, rules/routing/dashboard, parked-row owner, the N+1 contract steps, `ReinstallCompat` before rolling N+1 back). Service LLD v1.58 describes the platform-audit design.
- **Removed:** `internal/adapter/outbound/auditlog`, `service.AuditDeliveryService`, `port.AuditLogClient`/`PendingAuditEntryRepository`, `domain.PendingAuditEntry`, the postgres drain-side repository.
- **Observability:** `platform_audit_*` registered (`audit.InitMetrics`); the library's rules vendored (`deploy/helm/files/platform-audit.rules.yml`, Helm `prometheusrule-platform-audit.yaml`, raw `deploy/monitoring/platform-audit-rules.yml`) and its dashboard (`deploy/monitoring/dashboards/platform-audit.json`). The legacy `iam_catalog_admin_audit_delivery_total`, `…_pending_audit_entries` and `…_audit_delivery_enabled` and their alerts are fed from the Runner's `Observer` for the compatibility period. `platform_dependency_request_seconds{dependency="auditlog"}` is now observed by the library's client, same labels.
- **Taxonomy:** `config.plan.trial_profile.updated` (CAT-5a) is not yet in Audit Log's taxonomy: declared deploy-ahead (`audittest.PendingTypes`); its entries wait as `skew` until Audit Log ships it. `make audit-typecheck` (`audittypecheck`, a `go.mod` tool) runs in CI as a warning. The adapter sets `EntryType` from a variable, which the analyzer cannot see, so `test/unit/audit_types_test.go` lists each emitted type as a constant `audit.Entry` literal (what the analyzer checks) and `TestAuditEntryTypes_AreComplete` requires every `AuditEntry*` constant in `domain/audit.go` to be in it.
- **Tests:** repositories in the Postgres and e2e suites use a `Strict` Enqueuer (an entry the library would reject fails the test); new `TestAudit_TrialProfilePatchEnqueuesEntry` (CAT-5a) and `TestAudit_AdminTool` (the real binary: list, requeue, `-waiting` refused in release N); `TestAudit_AsBuiltAdoption` asserts `AssertNoDuplicates`; `make test-postgres` timeout 180 s → 900 s (a container per test, now with the conversion). `test/postgres/audit_test.go` covers the as-built conversion (old rows and an old pod's insert delivered under their old keys) and delivery through the Runner against `audittest`'s fake Audit Log; `test/unit/audit_types_test.go` checks the taxonomy.

### Fixed — CI: release Docker build and metric registry drift (2026-11-16)

- **`release.yml`: pass `go_private_token` to `docker/build-push-action`** — the `go mod download` step in the Dockerfile requires the secret for private module auth; it was wired in `ci.yml` but missing in `release.yml`, causing every release Docker build to fail with `go_private_token secret is missing or empty`.
- **`docs/observability/metric-registry.md` regenerated** (`make metrics-inventory`) — removed stale `plan_trial_profiles` enum values and description from `iam_catalog_admin_writes_total` and `iam_catalog_admin_optimistic_lock_conflicts_total` entries that no longer matched the `metrics.go` source.

### Security

- **Go 1.26.10 → 1.26.11** — fixes GO-2026-6859 / CVE-2026-97054 (`net/http`), flagged by both `govulncheck` (reachable from `valkey.Cache.Close`, `events.resolveVersion`, `auditlog.Client.WriteEntry`) and the Trivy image scan. `go.mod` → `go 1.26.11`; Dockerfile builder re-pinned to `golang:1.26.11-alpine@sha256:ae52b5bc…b0bb`.
- **`.trivyignore`: tzdata advisories in distroless.** `DLA-4792-1` expired 2026-10-31 and failed the Trivy gate; extended to 2027-01-31, and the new `DLA-4867-1` (tzdata 2026f) added with the same expiry (both same as iam-audit-log). The newest `static-debian12:nonroot` digest is still the pinned `afa5c872…` with tzdata 2026b, and the service never loads a zone.

### Added — CI assertion of the CD-19 access matrix (2026-10-26)

- **`.github/scripts/cd19-access-matrix.sh` + `cd19-access-matrix.py`**, run at the end of
  `helm-check.sh`: renders the chart with base, dev, staging and prod values and asserts, by parsing
  the YAML, what the policies allow — not just that they render. Istio AuthorizationPolicy:
  Entitlements (`cluster.local/ns/commercial/sa/commercial-entitlements`) and the `planReaders`
  principal (`workflow-app` / `workflow-definition-service`) each get exactly
  `GET /api/v1/internal/plans` (CAT-I2), the namespace rule is exactly
  `[iam, gateway, observability]`, no other principal or rule, Billing (`billing` /
  `commercial-billing`) nowhere. NetworkPolicy: `commercial` admitted only with pod label
  `commercial-entitlements`, `workflow-app` only with its pod selector, no namespace-only peer for
  `commercial`/`billing`/`bff`, no catch-all peer. Staging and prod fail if the AuthorizationPolicy
  is not rendered; base and dev (mesh off) say so explicitly.
- **CI: `validate-helm.yml` now actually runs.** It was a reusable workflow that no workflow called,
  so neither the chart lint/render nor this check ran in CI. `ci.yml` now calls it (gating `push`,
  shown in the PR summary) and `release.yml` gates `build` on it.

### Changed — platform-events/v2 v2.2.1 (2026-10-22)

- **platform-events v2.2.1 → v2.3.0, platform-gincommon → v2.6.0** (governance decision PA-D34): the outbox oldest-pending-age gauge is now `platform_outbox_oldest_pending_age_seconds`. v2.3.0 emits it alongside the deprecated `platform_outbox_oldest_pending_age` (same value) until the sunset (not before 2026-12-15); gincommon v2.6.0's registry has the new entry and flags the old name as deprecated. `docs/observability/metric-registry.md` regenerated (`make metrics-inventory`).
- **`platform-events/v2` v2.1.0 → v2.2.1**: handler-initiated dead-letters are settled once — after a successful `SendToDLQ` (handler ctx) the consumer deletes the message whatever the handler returns; a nil return after a *failed* `SendToDLQ` now leaves the message visible for retry (`platform_messages_failed_total{reason="dead_letter_error"}`) instead of deleting it; a message forwarded to the DLQ whose `DeleteMessage` fails is retried 3× and, if still undeleted, its redelivery to the same replica is deleted (12 h memory) instead of being forwarded again. v2.2.1 is the same code released with the go1.26.10 toolchain. This service only publishes (SNS); it has no SQS consumer, so the change does not affect it. No code change.

### Changed — deploy: platform namespace names gateway / observability

- Helm NetworkPolicy ingress selector `envoy-gateway-system` → `gateway` (Envoy Gateway data plane) and metrics-ingress selector `monitoring` → `observability` (Prometheus), matching the platform namespace list (AWS dev environment HLD). Staging/prod `commercialCallers.istio.existingCallerNamespaces` renamed the same way.

### Fixed — Helm SecurityPolicy merges with the Gateway policy (2026-10-22)

- **Helm: the route SecurityPolicy now merges with the Gateway-level policy**
  (`ingress.securityPolicy.mergeType`, default `StrategicMerge`, rendered into the SecurityPolicy
  spec only when non-empty). Without `mergeType`, Envoy Gateway applies only the most specific
  SecurityPolicy, so enabling this chart's HTTPRoute policy REPLACED the Gateway's on these routes —
  dropping its JWT validation and ext_authz (AuthZ Enrichment, which sets the trusted identity
  headers; IAM HLD §11.1). `mergeType` requires Envoy Gateway ≥ v1.8; set `""` only on an older
  gateway, and there leave the policy disabled. Dormant by default (`securityPolicy.enabled:
  false`).

### Added — CAT-I2 plan readers outside IAM (LLD v1.56)

- Helm `planReaders`: callers outside IAM admitted to the plan catalog read (CAT-I2) only. Each
  entry adds a NetworkPolicy rule (namespace + pod labels, API port) and, when the Istio
  AuthorizationPolicy renders, a rule for its ServiceAccount limited to
  `GET /api/v1/internal/plans`. Default entry: the Workflow Definition Service
  (`workflow-app/workflow-definition-service`, per the platform namespace list), answering
  Workflow open question I3 — the v1.53 NetworkPolicy lockdown had closed the API port to it.

### Merged — closed PR #16 revived onto `main` (LLD v1.55)

The observability-standard / production-readiness branch (its LLD rows 1.45/1.46 renumbered
1.53/1.54) merged with `main`'s RFC 9457, Commercial-gap and Go 1.26.10 work. Its entries are
further down this section; what changed in reconciling them:

- **Errors:** `main`'s RFC 9457 handling is kept; the branch's `NormalizeAuthErrors` and
  `HandleError` are dropped. Its request-deadline fix lives on as `abortWithError` (deadline →
  gincommon's `503 REQUEST_TIMEOUT`, disconnect → 499) and a field-level `VALIDATION_ERROR` now
  carries `validationErrors[].field`. `55P03` lock timeouts are `503 DB_UNAVAILABLE` (`pkg/pgstate`,
  now on pgcommon v2's structured helpers).
- **Operator routes** refuse both service identities (`iam-system` and `commercial-system`).
- **Metrics:** `main`'s `platform_dependency_request_seconds{dependency, result}` disabled
  platform-events' own series of that name (conflicting label set); AL-5 calls now use the shared
  registry collector (`operation="write_entry"`, `outcome`). `iam_catalog_admin_event_publish_total`
  is removed in favour of platform-events' `platform_messages_published_total`; the alert, the
  Helm `PrometheusRule` (which lacked it) and the dashboard follow.
- **`PlanCatalogChanged`** gets the same 3 s detached, logged publish, and `cat:plans` the delayed
  double delete.
- **Helm:** `iam-delegation` added to `networkPolicy.internalCallers` (CAT-7 caller);
  `values-prod.yaml` `APP_ENV: production` → `prod` (gincommon v2 refuses `production` at
  startup); `terminationGracePeriodSeconds` 45 → 50.
- `metricslint.sh` builds gincommon `/v2`'s `metricslint`; the metric inventory is regenerated.

### Changed

- **Runtime CA bundle (DLA-4845-1)** — distroless static-debian12 (pinned digest already the latest
  upstream) ships ca-certificates 20250419~deb12u1; deb12u2 removes the distrusted Comodo "AAA
  Certificate Services" and "emSign ECC Root CA - G3" roots. A new digest-pinned
  `debian:bookworm-slim` `certs` stage installs deb12u2 and its bundle replaces distroless's
  `/etc/ssl/certs/ca-certificates.crt` (148 certs, both roots absent; the Alpine builder's bundle
  still carries emSign). `.trivyignore` gains `DLA-4845-1 exp:2026-11-21`; remove both once
  distroless ships deb12u2.

- **`platform-gincommon/v2` v2.0.0 → v2.1.0** — additive release (RFC 9457 extension members);
  no new dependencies and no code change, the new extension API is not adopted.

- **Go toolchain 1.26.9 → 1.26.10** — fixes GO-2026-6809 (CVE-2026-111943, HIGH) in `crypto/x509`,
  which failed the govulncheck CI step and Trivy's image scan. `go.mod` directive updated to
  `go 1.26.10`; Dockerfile builder re-pinned to
  `golang:1.26.10-alpine@sha256:9ce231b2…f7ca`. `govulncheck` reports 0 findings.

- **RFC 9457 Problem Details adoption (complete)** — all HTTP error responses now carry
  `Content-Type: application/problem+json` and the standard `{type, title, status, detail,
  errorCode, traceId, timestamp}` envelope, served through `platform-gincommon/v2`'s
  `gincommon.AbortWithProblem` and the `*problem.Error` type. Domain sentinel errors are
  mapped by `domainToProblem` (`internal/adapter/inbound/http/errors.go`); the global error
  boundary is `gincommon.ObservabilityMiddlewares`. The last legacy error path — `GET /asyncapi`'s
  parse-failure response — was migrated from a custom `{"code":"internal_error","message":"..."}`
  body to `problem.NewInternalError(err)`, completing end-to-end RFC 9457 coverage. No custom
  error DTOs, no duplicate serialization logic.

### Added

- **CAT-I1 response wire contract test** (`TestInternalHandler_Departments_CAT_I1_WireContract`, `internal/adapter/inbound/http/internal_handler_test.go`) — decodes the handler's JSON response via a consumer-shaped struct (not `InternalDepartmentsResponse`) to pin all JSON field names (`id`, `code`, `name`, `is_system`, `is_active`, `record_version`) and the RFC 3339 `as_of` top-level field. Any field rename in `DepartmentResponse` now fails this test. Closes GM-GAP-004.

- **TND-Q3: five additional system departments seeded** — `000001_init_schema` extended to seed `TENDER_BD` (Tender / BD), `CONTRACTS` (Contracts), `PLANNING` (Planning), `HSE` (HSE), and `QA_QC` (QA / QC) as `is_system = true` catalog entries, bringing the global system-department count from 5 to 10. All five share the same immutability and retirement-prevention invariants as the original five (D-11, `chk_system_department_active`). Per-tenant activation/deactivation remains a concern for `iam-org-membership`; no per-tenant adjustment is made here (TND-Q3 §2.2, status: resolved at catalog layer).

- **`PlanCatalogChanged` SNS event** — CAT-5 plan patches now publish a `PlanCatalogChanged` event to `iam-catalog-events` after every successful write, so downstream consumers can immediately clear their `om:plans` caches instead of waiting for the 600 s TTL. Closes the `om:plans` cache-invalidation gap (no consumer exists yet for `catalog-orgm-plans-q`; publisher side is complete and infra-gated by `CATALOG_SNS_TOPIC_ARN`).
  - `port.EventNotifier` interface extended with `NotifyPlanChanged(ctx, code)`.
  - `SNSEventNotifier` now owns two publishers (one per `EventType` MessageAttribute: `DepartmentCatalogChanged` and `PlanCatalogChanged`) so SQS filter policies can route each to its own queue.
  - `PlanService.WithEventNotifier` injects the notifier; `notify()` calls it after every successful `Patch` and logs a `Warn` on error.
  - Schema: `internal/adapter/outbound/events/schemas/plan_catalog_changed.json` (payload: `code`, `change_type: "updated"`); CI drift-gated by `make schema-check`.
  - `api/asyncapi.yaml` updated with `PlanCatalogChanged` channel, operation, message, and payload schema.
  - Integration test: `TestNotifier_PlanChanged_PublishesGlueFramedPayload` and `TestNotifier_PlanChanged_ConsumerDecodesPayload` cover the full publish + Glue-decode round-trip against floci.

- **`DepartmentReactivated` change type** — `PATCH /operator/departments/:id` with `{"is_active": true}` now publishes `change_type: "reactivated"` instead of the previously incorrect `"renamed"`. `asyncapi.yaml` and `department_catalog_changed.json` schema updated to include the new enum value.

- **`pkg/pgstate` package** — Shared `IsOperatorOrSystemError(err)` helper (SQLSTATE class 57/58) extracted from both `internal/adapter/outbound/postgres/db.go` and `internal/adapter/inbound/http/middleware.go` into `pkg/pgstate/pgstate.go`. Arch-lint updated to declare `pgstate` as a component both adapter layers may depend on, eliminating the silent-divergence risk.

- **Tier 1 `platform_dependency_request_seconds` metric** — Outbound AL-5 calls are now observed on the platform-shared histogram (`dependency="auditlog"`, `result=success|transient_error|rejected|error`). `ObserveDependencyCall(dependency, result, duration)` helper in the metrics package; wired in `auditlog/client.go`.

- **`iam_catalog_admin_event_publish_total` metric** — Tier 3 counter tracking SNS publish attempts per event type and outcome (`success|error`). `RecordEventPublish(eventType, outcome)` helper; wired in `SNSEventNotifier.NotifyDepartmentChanged` and `NotifyPlanChanged`.

- **AL-5 distributed tracing restored** — `auditlog/client.go` creates a child span (`auditlog.WriteEntry`) via `gincommon.NewTracer` so background drainer calls are visible in Jaeger/Tempo. Span errors are recorded on transport failures, 429/5xx, and permanent rejections. Replaces the previously removed `otelhttp.NewTransport` client span.

- **`notify()` error logging** — Both `DepartmentService.notify()` and `PlanService.notify()` now log a structured `Warn` line when a publish fails (previously silently discarded), using the already-wired `s.logger`. Noop path (unset `CATALOG_SNS_TOPIC_ARN`) remains silent.

### Changed

- **Go toolchain 1.26.6 → 1.26.9** — fixes 12 stdlib vulnerabilities (GO-2026-6613, GO-2026-6612, GO-2026-6611, GO-2026-6610, GO-2026-6609, GO-2026-6608, GO-2026-6607, GO-2026-6605, GO-2026-6603, GO-2026-6600, GO-2026-6599; in `net/http`, `crypto/tls`, `html/template`, `net/textproto`). `go.mod` directive updated to `go 1.26.9`.

- **`platform-pgcommon` v1.3.0 → `/v2` v2.0.1** (CAT-GAP-011 — fleet alignment with `iam-audit-log`'s v2.0.1). All 17 Go source files updated: import paths changed from `platform-pgcommon/…` to `platform-pgcommon/v2/…`. `main.go`: `pgmetrics.InitWithRegisterer(name, version, reg)` replaced by `pgmetrics.InitWithIdentity(pgmetrics.IdentityFromLabels(constLabels), reg)` — the v2 API adopts the platform Observability Standard's `{domain, service, environment}` identity model instead of `{service, version}`.

- **Security and dependency updates** — `golang.org/x/net` v0.59.0 → v0.61.0 (GO-2026-6617: HTTP/2 HPACK encoder race); `prometheus/client_golang` v1.24.1 → v1.25.0; `redis/go-redis/v9` v9.22.0 → v9.23.0; `alicebob/miniredis/v2` v2.39.0 → v2.40.0; `aws-sdk-go-v2` core v1.47.1 → v1.47.3 (+ config v1.33.9, credentials v1.20.9, glue v1.171.0, sns v1.47.5, sqs v1.52.4, and all sub-module patch bumps); `x/crypto` v0.58.0, `x/sys` v0.49.0, `x/text` v0.43.0, `x/sync` v0.24.0. `govulncheck` reports 0 findings after all updates.

- **Swagger regenerated** — `docs/swagger/` now correctly includes `api_rate_limit_rps`, `api_request_budget_monthly`, `llm_token_quota_monthly`, `model_tier` in both `PlanPatchRequest` and `PlanResponse` definitions (fields existed in `dto.go` but were absent from the previously committed swagger artifacts).

- **CAT-I1 SLO published in README** — `### SLOs (published contract)` table added to the Observability section, documenting ≤30 ms p99 for CAT-I1/CAT-I2 with consumer alerting guidance (p99 > 500 ms threshold on `platform_dependency_request_seconds{dependency=catalog}`). Closes GM-GAP-005.

- **iam-group-mapping now an active CAT-I1 consumer** — `catalog-groupmap-q` SQS queue is provisioned and live; removed "(future)" qualifier from all README/ARCHITECTURE references to the Group Mapping Service as a CAT-I1 caller.

- **`platform-events` upgraded v1.4.0 → v2.1.0** — Import paths updated throughout (`/v2/pkg/...`). `events.InitWithRegisterer` replaced with `events.InitMetrics(MetricsIdentity{Domain, Service}, registerer)` in `main.go`. All 13 test packages pass with v2. Glue frame wire format is now identical between this service (publisher) and `iam-org-membership`/`iam-group-mapping` (consumers), closing CAT-GAP-001 and CAT-GAP-007.

- **`platform-gincommon` upgraded v1.3.0 → v1.6.0** — `Config` now requires `Domain` and `Environment` fields; all `gincommon.Config{}` literals in production and test code updated. `gincommon.MetricsHandler()` replaces `promhttp.Handler()` in `main.go`; `gincommon.NewSpanTracer` replaces the deleted `otel_tracer.go`. Gap-11 pin test (`TestIdentityBridgeMiddleware_NilTenantID_Accepted`) added.

- **`NewGlueCodecFromEnv` factory** — AWS region/endpoint resolved through `plateventsconfig.LoadSNS()` (same chain as the SNS publisher) so all AWS event-infrastructure settings share a single source. `main.go` no longer imports raw `aws-sdk-go-v2/config` or `aws-sdk-go-v2/service/glue`.

- **DB CHECK violation translation moved to the repository** — `pgcommon.IsCheckViolation`/`pgcommon.ConstraintName` calls removed from `department_service.go` (core layer, architectural violation). Translation now lives in `deptUpdateFromTx` inside `department_repository.go` (the correct outbound-adapter layer). `platform-pgcommon` import removed from the service layer.

- **`isOperatorOrSystemErrorSQLState` de-duplicated** — Previously private and identical in both `postgres/db.go` and `http/middleware.go`. Replaced by `pgstate.IsOperatorOrSystemError` from the new shared `pkg/pgstate` package.

- **All observability routed through platform libraries** — Direct `otelhttp`, `promhttp`, and `prometheus` imports removed from `main.go` and outbound adapters. Tracing: `gincommon.NewSpanTracer` (pgcommon pool), `gincommon.NewTracer` + `gincommon.InjectTraceContext` (AL-5 client). Metrics: `gincommon.MetricsHandler()`, `gincommon.MetricsRegisterer()`. No direct OTel TracerProvider management outside platform-gincommon.

- **Integration test `registerSchema` covers all produced schemas** — Previously registered only `DepartmentCatalogChanged`. Now iterates `eventsadapter.ProducedSchemas()` and registers every schema (currently `DepartmentCatalogChanged` + `PlanCatalogChanged`) in the same test registry.

- **Dependency updates** (minor/patch within same major): `platform-gincommon` v1.6.0, `platform-events/v2` v2.1.0, `aws-sdk-go-v2/service/glue` v1.168.0, `go.opentelemetry.io/otel` v1.47.0, `redis/go-redis/v9` v9.23.0, and several AWS SDK patch bumps.

### Fixed

- **`DepartmentReactivated` semantic correctness** — Re-activating a retired department (`PATCH` with `is_active: true`) previously published `change_type: "renamed"`. Now correctly publishes `"reactivated"`.
- **`notify()` observability** — SNS publish failures were silently discarded with `_ =`. Now logged at `Warn` level.
- **Duplicate SQLSTATE helper** — Two identical private functions were a silent divergence risk; removed in favour of `pkg/pgstate.IsOperatorOrSystemError`.
- **`plan_catalog_changed.json` tracking** — Schema file was created but not `git add`-ed; added to the index.

### Added

- **Real-binary e2e tier, run in CI as its own job** (iam-authz-enrichment's pattern). `test/e2ebinary` (`-tags=e2ebinary`, `make test-e2e-binary`) starts the compiled `catalog-admin-config` against the docker-compose stack (Postgres, Valkey, floci SNS/SQS/Glue) and a fake Audit Log, and checks what only `main()` wires: readiness, the metrics port and its identity labels, a CAT-1 write whose `DepartmentCatalogChanged` arrives Glue-framed on `catalog-orgm-q` and whose audit entry reaches Audit Log, the `iam-system` refusal, input validation, startup failure on a missing `VALKEY_URL`, and graceful shutdown honouring `SHUTDOWN_DELAY`. `validate-test.yml` gains a parallel `e2e-binary` job (compose stack → `make build` → `make test-e2e-binary`, dependency logs on failure), which gates `ci.yml` and `release.yml` like the `test` job. Each run creates and drops its own database and uses Valkey DB 9.
- **`docs/observability/`, matching `iam-org-membership`'s:** `README.md` (identity, tiers, who counts what, CI checks, SLOs), `metric-registry.md` (every metric by tier), `migration.md` (renamed and removed metric names) and `runbooks.md` (one entry per alert in `app-alerts.yml`, `slo-rules.yml` and `schema-registry-alerts.yml`).
  - `metric-registry.md` is generated by `make metrics-inventory` from platform-gincommon's registry and a real scrape (`.github/scripts/metrics-inventory.py`).
  - `make metrics-lint` (`.github/scripts/metricslint.sh`, now in `make ci` and `Validate / Quality`) runs platform-gincommon's `metricslint check` on the production scrape and `metricslint refs` on `deploy/` and `docs/`, and fails when the inventory is stale. The scrape comes from the new `TestStandard_ProductionRegistrationOrder`.

- **Every alert links to its runbook.** The 30 alerts in `app-alerts.yml`, `slo-rules.yml`, `schema-registry-alerts.yml` and the Helm `PrometheusRule` carry `runbook: "docs/observability/runbooks.md#<entry>"`. `.github/scripts/check-alert-runbooks.py` (in `make metrics-lint` and `Validate / Quality`) fails on an alert without a runbook heading or link; `--write` adds them.

### Changed

- **Environment variables passed to the shared libraries the way `iam-org-membership` passes them; Helm updated** (LLD v1.54 §12).
  - `PG_STATEMENT_TIMEOUT` / `PG_LOCK_TIMEOUT` are applied only by platform-pgcommon v2, with `SET LOCAL` on every transaction (PgBouncer-safe). The service's own `DSNFromEnv` / `ApplyStatementTimeout` are removed: they appended a `statement_timeout` startup option as well (double-applying it when the DSN came from `PG_*` parts) and applied it to `MIGRATION_DATABASE_URL`, capping every migration statement at 5 s in prod. `MigrationDSNFromEnv` is now `pgcommon.MigrationDSNFromEnv()`.
  - A lock timeout (SQLSTATE 55P03) answers `503 db_unavailable`, like a statement timeout (57014); it was an unhandled 500.
  - Helm `env`: removed `OTEL_SERVICE_NAME` (no longer read since tracing starts with `InitTracingWithConfig`; it had named traces `catalog-admin-config` while metrics said `iam-catalog-admin`) and `PG_SSLMODE` (ignored, because the `DATABASE_URL` secret is used verbatim; sslmode belongs in that URL). `OTEL_EXPORTER_OTLP_ENDPOINT` points at `otel-collector.observability.svc.cluster.local:4317` (it was `""`, which gincommon treats as `localhost:4317`). Added `PG_LOCK_TIMEOUT` (2s), `OTEL_EXPORTER_OTLP_INSECURE`, `OTEL_TRACES_SAMPLER_RATIO`, `OTEL_PROPAGATOR_BAGGAGE`, `OTEL_TRACES_IGNORE_REMOTE_PARENT_SAMPLED`, `LOG_LEVEL`, `LOG_SAMPLING` and `DOCS_ENABLED`, matching `iam-org-membership`.
  - Helm secrets: new `optionalEnvFromSecret` (`secretKeyRef.optional`, rendered into the chart's Secret only when given) carries `DOCS_AUTH_TOKEN`, which the code already read but the chart never passed.
  - `.env-example`: `OTEL_TRACES_EXPORTER=none` for local runs without a collector (the old comment wrongly said export was a no-op when the endpoint is unset), the PG timeout and slow-query vars, and the logging/tracing options; corrected the stale `PG_MIN_CONNS` note (pgcommon v2 accepts 0 and defaults to 0 with `PG_BOUNCER_MODE=true`).
- **`iam_catalog_admin_*` collectors are built with gincommon's Tier 3 constructors** (`NewCounterVec` / `NewGaugeVec` / `NewGauge` / `NewHistogramVec`), as in `iam-org-membership`, instead of `prometheus.New*`. gincommon injects the identity and rejects a bad name, suffix or label at startup. The collectors are nil until `Register` (a no-op before `ObservabilityMiddlewares` sets the identity), and call sites record through nil-safe helpers (`IncCacheHit`, `IncWrite`, `ObserveRequest`, `AddAuditDelivery`, ...). `Register` takes only the registerer. `validate_metrics.py` now parses the gincommon calls and fails on any `prometheus.New*`. Test binaries that read metric values set the production identity in `TestMain`; the e2e harness uses `service="iam-catalog-admin"`.
- The schema-registry alerts pointed at `internal/adapter/outbound/eventbus/schemas/`; the path is `internal/adapter/outbound/events/schemas/`.
- **`iam_catalog_admin_audit_delivery_total{outcome}` uses the registry's `outcome` values: `success`, `failure`, `error`** (were `delivered`, `rejected`, `retry`; same meaning). `metricslint check` rejected the old values. No alert or dashboard used them. See `docs/observability/migration.md`.
- **Shared libraries at their latest releases, used the way `iam-org-membership` uses them** (LLD v1.54).
  - `platform-gincommon` v1.4.0 → **v1.6.0** (`platform-pgcommon/v2` v2.0.0 and `platform-events/v2` v2.0.0 were already latest). v1.6.0 adds `OTEL_TRACES_EXPORTER=none` / `OTEL_EXPORTER_OTLP_ENDPOINT=none` to switch trace export off.
  - Tracing starts with `gincommon.InitTracingWithConfig` using the same service/version/domain/environment identity as the metrics. `InitTracingFromEnv` read domain and environment from the environment on its own, so traces could disagree with metrics.
  - `db.query` spans use `gincommon.NewSpanTracer`. The hand-rolled `postgres/otel_tracer.go` (`NewOTelTracer`) is removed, and `go.opentelemetry.io/otel` is no longer a direct dependency.
  - `/metrics` is served by `gincommon.MetricsHandler()` instead of `promhttp.Handler()`. It serves exactly `MetricsRegisterer`'s registry, and a collector that fails mid-scrape no longer blanks the page.
  - `isOperatorOrSystemErrorSQLState` (HTTP and postgres) now calls `pgcommon.IsOperatorIntervention`/`IsQueryCanceled`/`IsSystemError` instead of matching the SQLSTATE text or `pgconn` codes. Behaviour is unchanged.

### Fixed

- **CI Trivy gate failed on `DLA-4792-1`** (tzdata 2026b → 2026c, severity UNKNOWN) in the distroless base image. No patched image exists upstream yet: the newest `gcr.io/distroless/static-debian12:nonroot` still ships 2026b. Added `.trivyignore` with a reason and `exp:2026-10-31`, wired into the gate step only (`trivyignores:`; the SARIF upload stays unfiltered), matching iam-audit-log and iam-org-membership; the service never loads a timezone (all timestamps UTC). Re-pinned the base image to the newest digest (`sha256:afa5c872…`, base-files deb12u15). Remove the entry and re-pin once distroless ships tzdata 2026c.
- **Production-readiness review fixes** (LLD v1.54).
  - **Forged identity headers.** The NetworkPolicy let any pod in the namespace reach the API port, and roles arrive as trusted gateway-injected headers, so any pod could act as `platform_operator`; with `x-user-id: iam-system` its write was audited with no actor. The API port now admits only the gateway and `networkPolicy.internalCallers` (org-membership, group-mapping, audit-log by default), and operator routes reject the `iam-system` service identity with 403 `insufficient_role`.
  - **A hung SNS call held CAT-1/CAT-2 responses up to the 30 s request deadline** after the write had committed, and a client disconnect cancelled the publish. `DepartmentCatalogChanged` now publishes on a context detached from the request's cancellation, bounded at 3 s.
  - **Publish failures were silent:** the error was discarded and the publisher had no logger. Both now log.
  - **Department `code`/`name` were unvalidated.** `" OPS "` was stored as a code distinct from `"OPS"`, values were bounded only by the 1 MB body, and a NUL byte reached Postgres as a 500. `code` must match `^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`; `name` and plan `display_name` are trimmed and limited to 200 characters without control characters (400 `validation_error` with `field`). Any Postgres data exception (SQLSTATE class 22) is a 400 rather than a 500.
  - **A read racing a write could re-cache the old catalog for the full TTL**, after the event had already told consumers to reload. `cat:departments`/`cat:plans` are deleted again 2 s after the write, and a failed delete is logged instead of discarded.
  - **Rollouts could reset in-flight requests:** the server now keeps serving for `SHUTDOWN_DELAY` (5 s) after SIGTERM before draining, so endpoint removal reaches kube-proxy and the gateway first (the distroless image has no `sleep` for a `preStop` hook).
  - **Coverage 98.5% → 99.9%** (merged, all four tiers), with tests for previously untested behaviour: the production event-codec path against a fake Glue endpoint (registered, not-AVAILABLE and unregistered schema versions), a produced event whose schema file is missing failing startup, a malformed topic ARN and an unregistrable schema failing construction, cache-`Set` failures being logged while reads still succeed, an unreadable PATCH body answering 400, and the AsyncAPI renderer's empty-schema case. A dead branch in `asyncRefName` was removed.
  - The e2e suite's Go test timeout is 7 minutes (`make test-e2e`, `make test-ci`), up from 5: a green run took 288 s on a loaded machine. It still fits the 20-minute `Validate / Test` job.
  - Helm sets `GOMEMLIMIT: 230MiB` (~90% of the 256Mi limit), and the AL-5 client drains response bodies so its connections are reused.

- **A request timeout returned `500 internal_error`, and metrics recorded it as 200.**
  - `gincommon.TimeoutMiddleware` was registered outside `ObservabilityMiddlewares`. It is now `GinConfig.RequestTimeout` (30 s, `DefaultRequestTimeout`), which runs it innermost.
  - `HandleError` wrote the request's `context.DeadlineExceeded` as an unhandled 500. Now `leaveToRequestContext` aborts without writing so gincommon writes its 503 and counts `platform_http_request_timeouts_total`. A client disconnect is recorded as 499.
  - `NormalizeAuthErrors` left `c.Writer` on its buffer, and its empty trailing `Write` flushed a 200, so gincommon's 503 was never sent. Its `bufferedWriter` now buffers only a 401, passes every other status through, and restores the real writer. Ported from `iam-org-membership`.

### Added

- **`plans.audit_query_window_days`** (LLD v1.41, CAT-D15), the HLD §6.6 audit log query window, read by the Audit Log Service from CAT-I2. This closes the last open item of Audit LLD AL-Q13.
  - Schema: migration `000003` adds `int NOT NULL CHECK (> 0)`, seeded Starter 365 / Pro 1095 / Enterprise 2555. The backfill runs with `trg_touch_plans` disabled, so no `record_version` moves.
  - API: returned by CAT-4/CAT-5/CAT-I2 and editable through CAT-5 (`>= 1`, else `400 validation_error`). CAT-5's audit entry diffs it.
- **CAT-1/CAT-2/CAT-5 writes are audited in the Audit Log Service (CAT-Q7 resolved, LLD v1.40 §7.6.1, CAT-D14).**
  - Write path: each write's repository transaction also inserts the AL-5 entry into the new `pending_audit_entries` table (migration `000002`), so a committed write always has its entry and a rolled-back one never does. Update paths `FOR UPDATE`-lock the pre-image for the before/after diff.
  - Delivery: a background drainer in every pod (`cmd/catalog-admin-config/audit_delivery.go`) POSTs rows to `POST /api/v1/internal/audit-entries` and deletes them on `201`/`200`. It retries `429`/`5xx`/transport errors with backoff and parks other `4xx` as `failed`. It never runs on a request path.
  - Mapping: `config.department.created`/`config.department.updated`/`config.plan.updated`, with source names `DepartmentCreated`/`DepartmentUpdated`/`PlanUpdated`. These are AL-5 provenance labels, not SNS events.
  - Idempotency key: `uuidv5(table:id:record_version:updated_at)`. `updated_at` keeps keys unique after a database restore rolls `record_version` back.
  - Tenant: every entry is platform-owned and carries Audit Log's platform-scope tenant sentinel.
  - Config: `AUDIT_LOG_BASE_URL` (unset = delivery off, entries accumulate) and `AUDIT_PLATFORM_TENANT_ID` (required with the URL; startup fails otherwise), plus `AUDIT_DELIVERY_INTERVAL`/`AUDIT_DELIVERY_BATCH_SIZE`/`AUDIT_LOG_TIMEOUT`. The Helm chart has the env vars and opens NetworkPolicy egress to Audit Log only when the URL is set.
  - Monitoring: metrics `iam_catalog_admin_audit_delivery_total{outcome}` and `iam_catalog_admin_pending_audit_entries{status}`; alerts `IAMCatalogAdminAuditEntriesRejected` and `IAMCatalogAdminAuditDeliveryStalled`.
- **`DepartmentCatalogChanged` is Glue-framed and schema-governed, like every IAM event** (LLD v1.37).
  - Codec: the SNS publisher's `events.WithCodec(ValidatingCodec(GlueCodec))` validates the payload against the embedded schema, then prepends the Glue header and sets `dataschema`.
  - Version resolution: the Glue version is looked up once at startup by definition (`GetSchemaByDefinition`) and must be `AVAILABLE`; an unregistered definition fails startup.
  - Schema: `api/asyncapi.yaml`'s payload is now the `data` object (OPEN), and `schema-gov extract` derives `internal/adapter/outbound/events/schemas/department_catalog_changed.json` from it with a CI drift gate.
  - Workflows: `schema-registry`/`schema-prune`/`freeze-watchdog`/`schema-health-quarterly`.
  - Makefile: `extract-schemas`/`schema-check`/`schema-validate`/`schema-register`/`schema-verify`/`schema-prune`.
  - Monitoring: `deploy/monitoring/schema-registry-alerts.yml`.
  - Config: `GLUE_REGISTRY_NAME` is required with `CATALOG_SNS_TOPIC_ARN` outside dev.
  - Local dev: floci provisions the registry and schema.
  - Tests: a new `test/integration` floci tier, part of `make test-ci` and the coverage merge.

- **`GET /asyncapi.yaml` infra route**: The embedded `api/asyncapi.yaml` event contract is now
  served unauthenticated at `GET /asyncapi.yaml` alongside `/healthz` and `/readyz`. Spec bytes
  are passed through `RouterConfig.AsyncAPISpec` so `adapters_inbound` does not import the
  `api/` embed package directly. `api_embed` registered as a component in `.go-arch-lint.yml`.

- **`platform-events` v1.4.0 direct dependency**: `SNSEventNotifier` now publishes via
  `platform-events.Publisher` (`events.NewSNSPublisher` + `config.LoadSNS()`). `aws-sdk-go-v2`
  and sub-packages are now indirect (transitive through platform-events). Publisher-level
  Prometheus counters registered via `events.InitWithRegisterer`. `EventType` MessageAttribute
  configured at publisher construction via `events.WithAttributes`. `tenant_id` is explicitly
  absent from the envelope (global non-tenant-scoped event); `assert.Empty(t, env.TenantID)`
  locks this contract in the test suite.

- **`port.Logger` interface** (`internal/core/port/logger.go`): minimal duck-typed `Warn`
  interface; `DepartmentService.WithLogger()` and `PlanService.WithLogger()` inject the service-
  layer logger. Cache `Set` failures are now surfaced at WARN level instead of silently discarded.

- **`GET /asyncapi` interactive viewer**: The `asyncAPICatalogHandler` now serves a browsable
  BCBP-themed HTML event catalog at `GET /asyncapi` (parsed from the embedded `api/asyncapi.yaml`
  via `go.yaml.in/yaml/v3`). Raw YAML remains at `GET /asyncapi.yaml`. Both are unauthenticated
  infra routes alongside `/healthz` and `/readyz`.

- **Floci local dev emulator** (`floci/floci:2.1.0-compat`): replaces the previous LocalStack
  reference in `.env-example` comments. `docker-compose.yml` now includes `floci` (host port 4568)
  and `floci-ui` (host port 4501) services; `scripts/init-floci.sh` provisions the
  `iam-catalog-events` SNS topic, `catalog-orgm-q`/`catalog-groupmap-q` SQS queues + DLQs, and
  both SNS→SQS subscriptions on container start. No Glue Schema Registry needed — this service
  publishes plain CloudEvents JSON (no Glue wire format). Set the AWS vars in `.env-example` to
  activate `SNSEventNotifier` against Floci during local dev.

- **Gap-12 fix — `DepartmentCatalogChanged` event publishing:** `port.EventNotifier` interface
  (`internal/core/port/event_notifier.go`); `NoopEventNotifier` default
  (`internal/adapter/outbound/events/noop_notifier.go`); `SNSEventNotifier` real implementation
  publishing to `iam-catalog-events` SNS topic with `EventType` MessageAttribute for SQS filter
  policies (`internal/adapter/outbound/events/sns_notifier.go`). `DepartmentService.notify()`
  called after every successful CAT-1 and CAT-2 write (best-effort, fail-open). `main.go`
  auto-selects `SNSEventNotifier` when `CATALOG_SNS_TOPIC_ARN` is set, else falls back to noop with a
  warning log. Downstream consumers (`iam-org-membership` via `catalog-orgm-q`,
  `iam-group-mapping` via `catalog-groupmap-q`) drop worst-case propagation from ~11 minutes to
  <1 second once infra provisions the topic and queues. See `deploy/messaging/README.md`.

- Initial extraction of the Catalog / Admin Config Service from `iam-org-membership`
  (ADR-0007) — global `departments` and `plans` reference tables, with no `tenant_id`
  and no RLS (LLD §10).
- CAT-1/CAT-2 department create/patch, CAT-3 delete-blocked, CAT-6/CAT-7 department
  read; CAT-4/CAT-5 plan list/get/patch; CAT-I1/CAT-I2 mesh-only bulk reads for
  `iam-org-membership`'s read-cutover.
- Two-tier `cat:departments`/`cat:plans` Valkey cache (60s TTL), advisory-only
  (CAT-FAIL-1 — every miss/timeout falls through to Postgres).
- `iam-org-membership` read-cutover: `CatalogReader`/`CatalogAdminClient` ports, a
  stale-if-error two-tier cache (`om:departments`/`om:plans` + 24h `:stale` fallback),
  and rewired `DepartmentService`/`DeptMembershipService`/`ProvisioningService`/
  `AuthZService` consumers.
- Helm chart (`deploy/helm/`) and CI/CD pipeline (`.github/workflows/`), both ported
  from `iam-user-profile`'s conventions and scaled to this service's shape (no
  outbox/SNS/SQS/S3/Glue, no RLS/GUC, single binary).
- Test coverage uplift to 98.9% (242 scenarios).
- `TestRoles_AppRoleHasNoBYPASSRLS` — verifies `catalog_admin_app` has no `BYPASSRLS`.
- `IAMCatalogAdminInternalErrorRate` and `IAMCatalogAdminOptimisticLockConflicts` alerts.
- `CATALOG_TTL_SECONDS` env var for the `cat:departments`/`cat:plans` cache TTL.
- `deploy/monitoring/slo-rules.yml` — multi-window burn-rate SLO alerts for the three §11.1
  route-class latency targets, mirroring `iam-org-membership`'s own SLO-rules pattern.
- `.github/workflows/validate-test.yml`'s Swagger staleness check (`check-swagger-stale.sh`
  existed but was never wired into CI).
- Helm chart: `imagePullSecrets`, a writable `/tmp` `emptyDir` (required by
  `readOnlyRootFilesystem: true`), `podAnnotations`/`podLabels`/`nodeSelector`/`tolerations`
  pass-through, `serviceAccount.name` override — parity with `iam-org-membership`'s chart.

### Changed

- **Migrated to the platform libraries' Enterprise Platform Observability Standard metrics contract** (platform-gincommon / platform-pgcommon / platform-events, unreleased). The libraries now emit only `platform_*` names; nothing of this service had been deployed, so there is no compatibility period.
  - Identity: `gincommon.Config.Domain = "iam"` (else `OBSERVABILITY_DOMAIN`, now also in the Helm values and `.env-example`) and `Config.Environment = APP_ENV` (trimmed, lowercased). Every metric carries `{domain, service, environment}`; `version` is only on `platform_build_info`.
  - `pgmetrics.InitWithRegisterer` → `pgmetrics.InitWithIdentity`, `events.InitWithRegisterer` → `events.InitMetrics`, both with the identity from `gincommon.MetricsConstLabels()`, run before `pgcommon.NewPool`; registration warnings are logged and an identity error aborts startup.
  - Alerts (`deploy/monitoring/app-alerts.yml`, Helm `prometheusrule.yaml`) and the release health gate query `platform_http_requests_total` / `platform_http_request_duration_seconds_bucket` instead of the removed `http_requests_total` / `http_request_duration_seconds_bucket`, aggregated `by (domain, service, environment)`; the gate filters `domain="iam",environment="prod"`.
  - `APP_NAME` (the `service` label) is now `iam-catalog-admin` (Helm, `.env-example`, Makefile, code default), was `catalog-admin-config`: gincommon derives the Tier 3 prefix from it, and `catalog-admin-config` would require `iam_catalog_admin_config_*` names. The binary and image entrypoint keep the `catalog-admin-config` name.
  - `APP_ENV` must be `local|dev|test|staging|prod`. The prod/staging-only TLS checks and the Swagger docs gate keyed on `"production"`, which the chart (`APP_ENV: prod`) never set, so they were silently off in prod; they now key on `"prod"`. `isDevEnv` no longer accepts `development`.
- **Audit delivery is on by default in-cluster** (LLD v1.44). Helm `AUDIT_LOG_BASE_URL` = `http://iam-audit-log.iam.svc.cluster.local:8080` (Audit LLD rev 0.17, AL-Q17). The audit egress rule is narrowed from any namespace to this release's own namespace, where Audit Log is deployed. The peer is `podSelector`-only, so no namespace name is hardcoded. Set the URL to `""` to turn delivery off.
- **`AUDIT_PLATFORM_TENANT_ID` now defaults to Audit Log's published `platform_tenant` sentinel `00000000-0000-0000-0000-0000000000b1`** in the Helm chart and `.env-example` (Audit LLD rev 0.15, AL-D14; LLD v1.43). Delivery still waits on `AUDIT_LOG_BASE_URL`: Audit Log's own mesh address is its open AL-Q17.

- `catalog_admin_request_duration_seconds` is now a Histogram, not a Summary (CAT-D13) — a
  Summary's client-side quantiles can't feed a burn-rate SLO's error-budget ratio.
- All third-party Go dependencies bumped to latest (`go get -u ./...` + `go mod tidy`): `pgx/v5`
  v5.10.0→v5.11.0, `go-redis/v9` v9.8.0→v9.22.0, `testify` v1.11.1→v1.12.1, `swaggo/swag`
  v1.8.12→v1.16.6, `go.opentelemetry.io/otel` v1.45.0→v1.46.0, plus indirect transitive bumps.
  `docs/swagger/*` regenerated (`make swag`) and diffed — no OpenAPI-surface change.

- Logs, metrics, and traces now follow `iam-org-membership`/`iam-realm-provisioner`:
  `gincommon.InitTracingFromEnv()` always (OTLP export still no-op until a collector is set),
  `ObservabilityMiddlewares` primed before collector registration, `pgmetrics.InitWithRegisterer`
  on gincommon's registerer, and `pgCfg.Tracer = NewOTelTracer` for `db.query` spans.
- Database connection, config, and error classification now follow the same siblings:
  `platform-pgcommon` bumped to v1.3.0; `wrapConnErr` remaps SQLSTATE 08/53/57/58 via
  `IsConnectionException`/`IsInsufficientResources`/`IsPgError`; inbound HTTP no longer
  imports `pgconn`; `MigrationDSNFromEnv()` takes no `appDSN` argument; test seed/assert
  SQL goes through `test/dbseed` (`pgcommon.NewPool`/`WithConn`) instead of a raw `pgxpool`.
- `test/postgres`/`test/e2e` parallelized (`t.Parallel()`) — `make test-ci` ~3x faster.
- Postgres config resolved via `pgcommon.ConfigFromEnv()`; error matching via
  `pgcommon.IsUniqueViolation`/`IsCheckViolation`/`ConstraintName`.
- `/healthz` now serves `gincommon.HealthHandler()` directly.
- Metrics unified under the `catalog_admin_` prefix; `/metrics` moved to a dedicated
  `METRICS_PORT`.
- `cache.go`/`middleware.go` log through the structured logger instead of stdlib fallbacks; server
  goroutines `recover()` and log-then-exit on panic.
- Postgres migrations consolidated into a single `000001_init_schema` file.

### Fixed

- **Audit delivery hardening** (LLD v1.42, found in a production-readiness review of v1.40):
  - Idempotency key now includes `updated_at`. Without it, a restore to an older backup would make the next edit reuse a key Audit Log already held, and the change would be dropped as a replay.
  - Claims lease rows for batch × timeout + 30 s, and `MarkRetry` sets the backoff. The 2 s backoff-as-lease let other replicas re-claim and re-send rows still waiting in a slow batch.
  - Only a fully delivered batch re-drains at once, so an Audit Log outage isn't hit with the whole backlog back to back.
  - The backlog gauge is reported with delivery off, and there is a new `iam_catalog_admin_audit_delivery_enabled` gauge, so a forgotten `AUDIT_LOG_BASE_URL` raises `IAMCatalogAdminAuditDeliveryStalled`.
  - Metadata over AL-5's 8 KiB limit is capped to the changed field names instead of being permanently rejected.
  - LLD §15.1 now states that audit entries carry operator user ID/IP/user agent until delivered.
- **CAT-Q7 addressed against Audit Log's AL-5 direct-write contract** (LLD v1.39, §7.6.1, CAT-D14). The contract now exists (Audit LLD rev 0.13), so the LLD specifies Catalog's side: the entry-type mapping for CAT-1/CAT-2/CAT-5, actor/target/metadata, the idempotency key, and durable same-transaction delivery following `iam-realm-provisioner`. One blocker goes back to Audit Log: AL-5 requires `tenant_id`, and Catalog writes are global. Audit Log has since resolved that with a platform-scope tenant sentinel, and v1.40 implements the design (see **Added**).
- **The LLD contradicted itself about whether this service publishes events** (LLD v1.38). §3.3.3, the §7 intro, §7.5, §7.6 and the dependency-edge note still said it publishes no events and doesn't depend on `platform-events`. §7.2 and the code have published `DepartmentCatalogChanged` through `platform-events.Publisher` since v1.36. The stale passages, the §3.1 `require` block and the §3 package tree are corrected. §7.2 now states that creates, renames and retires are one event type (told apart by `change_type`) and that plan writes (CAT-5) publish no event. Docs only.
- **Terraform example subscribed both catalog queues with `raw_message_delivery = false`.** The platform-events SQS consumer doesn't unwrap SNS notifications, so every message would have failed downstream. It's now `true`, matching floci and iam-delegation.
- **The Helm chart couldn't enable the notifier.** It had no `CATALOG_SNS_TOPIC_ARN` env var and no 443 egress (SNS/Glue/STS). The chart now has env vars, NetworkPolicy egress gated on the topic, and an IRSA note.
- **`cmd/` and `internal/adapter/outbound/events` tests never ran in CI.** Neither package was in `TEST_INTERNAL_PKGS`; both are now.
- **`deploy/messaging/README.md` marked the `iam-group-mapping` catalog consumer as done.** No such consumer exists (Gap-14); the README now says so.

- **`record_version: 0` (or omitted) now returns `400 validation_error`** instead of a
  misleading `409 optimistic_lock_conflict` in `DepartmentService.Patch` and
  `PlanService.Patch`. `record_version` starts at 1 in the DB; a zero value means the client
  omitted the field entirely.

- **`io.ReadAll` error handled in `DepartmentHandler.Patch`**: previously discarded with `_`,
  leaving the body reset to partial bytes. Now returns `400 validation_error` immediately.

- **`as_of` timestamp in CAT-I1 response** captured before the service call instead of after
  response assembly, so it accurately reflects when the catalog snapshot was fetched.

- **`isOperatorOrSystemErrorSQLState` in `db.go`** now uses `errors.As(err, &pgErr)` to read
  `pgErr.Code` directly instead of `strings.Contains(err.Error(), "SQLSTATE 57")` string
  matching. Requires `pgconn` import in the outbound postgres adapter (correct layer).

- **Metrics double-counting resolved**: `WritesTotal` and `OptimisticLockConflicts` were
  incremented in both the HTTP handler layer and the Postgres repository layer. Handler-layer
  calls removed; sole recording point is the repository (inside `withPool` callback).

- **`domain` ConstLabel added to all `iam_catalog_admin_*` primary metrics** per the Enterprise
  Platform Observability Standard Tier 3 requirement. `legacyConstLabels` strips both
  `domain` and `environment` from the deprecated `catalog_admin_*` series.

- **`stdlib log.Printf` fallback removed** from `middleware.go` and `valkey/cache.go`; all
  output now routes exclusively through `platform-gincommon`'s structured logger.

- `errors.go` now sources `trace_id` via `gincommon.TraceIDFromContext`, matching `middleware.go`,
  instead of the raw OTel SDK API.
- `main.go`'s Postgres DSN assembly (`postgres.DSNFromEnv`) no longer corrupts `DATABASE_URL` when
  combined with `PG_STATEMENT_TIMEOUT`.
- Flaky metrics-assertion tests now assert before/after deltas instead of absolute counter values.
- Two hand-rolled test-only `pgx.Rows` mocks (`test/dbseed/pool.go`'s `bufferedRows`,
  `repo_whitebox_test.go`'s `mockRows`) updated for pgx v5.11.0's new `TypeMap()` interface method —
  no production code implements `pgx.Rows` directly, so no production behavior changed.
- `postgres.DSNFromEnv`'s no-`DATABASE_URL` branch (the `PG_*`-vars path, always applying
  `ApplyStatementTimeout`) had no direct test — closed the gap with
  `TestDSNFromEnv_NoDatabaseURL_AppliesStatementTimeout`, taking merged coverage to 100%.

### Removed

- The deprecated `catalog_admin_*` twins of the `iam_catalog_admin_*` business metrics (and `scripts/validate_metrics.py` now rejects that prefix). No shipped rule or dashboard used them.
- Reverted a local `audit_log` table — no Audit Log Service ingest contract exists yet.
- Superseded rollout/gap-analysis docs; content is now in the LLD's own decision register.
