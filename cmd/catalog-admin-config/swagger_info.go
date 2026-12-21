// Package main global Swagger annotations. `swag init` reads this file
// (via `-g swagger_info.go`) to build the top-level OpenAPI/Swagger
// specification — title, version, host, base path, security schemes,
// and tag descriptions. Per-handler `// @…` annotations live next to
// each handler function under internal/adapter/inbound/http/.
//
// Mirrors the sibling iam-org-membership pattern so developers moving
// between services see the same layout. Regenerate the spec with:
//
//	make swag
//
// The generated files under docs/swagger/ are checked into the repo;
// CI's make swag-check fails a PR whose annotations diverge from them.
//
// @title           IAM Catalog / Admin Config API
// @version         1.0
// @description     Authoritative system of record for the platform's three catalogs: the global department catalog, the plan entitlement catalog, and the roles catalog (ADR-0009). Extracted from Org & Membership per ADR-0007 Wave 1.
// @description
// @description     **Catalogs.** `departments` and `plans` are global, non-tenant-scoped reference tables (no `tenant_id`). `roles` has a `tenant_id` column for application-level scoping only (no RLS/GUC) — platform-default roles have `tenant_id IS NULL` and are shared across all tenants; tenant custom roles have a specific `tenant_id`. CAT-1/CAT-2 publish `DepartmentCatalogChanged`, CAT-5 publishes `PlanCatalogChanged`, and CAT-R1/CAT-R3 publish `RoleCatalogChanged` to SNS best-effort after commit — see `GET /asyncapi` for the full event contract.
// @description
// @description     **Route prefixes.**  `/api/v1/departments` — any authenticated caller (JWT via gateway), read-only.  `/api/v1/operator/*` — platform operators (`platform_operator` role): department writes and plan reads/writes.  `/api/v1/tenants/:id/roles` — tenant admin/owner (`tenant_admin` or `tenant_owner` role, with JWT tenant matching path `:id`): role CRUD.  `/api/v1/internal/*` — in-mesh services only (`iam-system` role): bulk catalog reads for other IAM services' caches.
// @description
// @description     Department/plan mutations use optimistic locking (`record_version`). Role mutations use last-write-wins (no `record_version` on the roles table).
//
// @contact.name   BCBP Solutions
// @contact.email  sharmila.dayalan@bcbpsolutions.com
//
// @license.name   Proprietary
//
// @host      localhost:8081
// @BasePath  /api/v1
//
// @securityDefinitions.apikey UserID
// @in                         header
// @name                       x-user-id
// @description                Authenticated user UUID injected by the API gateway. Use `iam-system` for in-mesh service calls hitting `/api/v1/internal/*`.
//
// @securityDefinitions.apikey TenantID
// @in                         header
// @name                       x-tenant-id
// @description                Tenant UUID injected by the API gateway. Present on every request per the gateway contract even though this service's own data is tenant-agnostic.
//
// @securityDefinitions.apikey TenantRoles
// @in                         header
// @name                       x-tenant-roles
// @description                Comma-separated tenant-role list injected by the API gateway. Operator routes require `platform_operator`; tenant role routes require `tenant_admin` or `tenant_owner` (with JWT tenant matching path); internal routes require `iam-system`.
//
// @tag.name         departments
// @tag.description  Global department catalog (CAT-6, CAT-7)
//
// @tag.name         operator
// @tag.description  Platform operator writes — departments (CAT-1, CAT-2, CAT-3) and plans (CAT-4, CAT-5)
//
// @tag.name         tenants
// @tag.description  Tenant-scoped role catalog (CAT-R1, CAT-R2, CAT-R3, CAT-R4) — requires tenant_admin or tenant_owner with JWT tenant matching path :id
//
// @tag.name         internal
// @tag.description  In-mesh bulk catalog reads (CAT-I1, CAT-I2, CAT-I3) — iam-system only
package main
