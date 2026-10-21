package domain

import "time"

// TenantPlan mirrors the tenant_plan enum in this service's DB (LLD §4.2).
// Core (iam-org-membership) keeps its own local copy of this same enum on
// tenants.plan — a Postgres ENUM type cannot be shared across databases
// (LLD §4.2) — so referential integrity there is an app-level check, not a
// cross-database FK.
type TenantPlan string

const (
	PlanStarter    TenantPlan = "starter"
	PlanPro        TenantPlan = "pro"
	PlanEnterprise TenantPlan = "enterprise"
)

// BrandingLevel mirrors the branding_level enum (LLD §4.2).
type BrandingLevel string

const (
	BrandingNone BrandingLevel = "none"
	BrandingLogo BrandingLevel = "logo"
)

// Plan is the global operator entitlement catalog row (LLD §4.2). PK is the
// code. Operator PATCH-only (CAT-5) — the tier set is fixed to the ENUM, no
// create/delete API (PLAN-4).
//
// NULL semantics (CAT-D6): WorkflowTemplateLimit, TenderLimit,
// LLMTokenQuotaMonthly, APIRequestBudgetMonthly are nil when "unlimited".
// APIRateLimitRPS is always a finite positive value (NOT NULL in the DB —
// an unlimited burst rate would leave the Envoy ingress without protection).
//
// CD-16(b) mapping: TenderLimit in this catalog == concurrent_tender_limit
// in the Entitlements service and Commercial HLD §6.2/§7.3. Same meaning:
// concurrent active tenders (tenders with an assigned workflow). NULL = unlimited.
type Plan struct {
	Code                  TenantPlan
	DisplayName           string
	WorkflowTemplateLimit *int // nil = unlimited
	TenderLimit           *int // nil = unlimited
	// LLMTokenQuotaMonthly is the plan-tier baseline monthly LLM token budget
	// (Commercial HLD §6.2, CD-16a). nil = unlimited. bigint in the DB so
	// values above 2,147,483,647 are valid. Per-tenant overrides are owned by
	// the Entitlements service.
	LLMTokenQuotaMonthly *int64 // nil = unlimited
	// APIRequestBudgetMonthly is the plan-tier baseline monthly API request
	// budget (Commercial HLD §6.2, CD-16a). nil = unlimited. bigint in DB.
	APIRequestBudgetMonthly *int64 // nil = unlimited
	// APIRateLimitRPS is the plan-tier baseline API sustained rate limit in
	// requests per second (Commercial HLD §6.2, CD-16a, IAM HLD §7.3 int NOT
	// NULL). Always a positive finite value — no unlimited RPS.
	APIRateLimitRPS   int
	TrialDurationDays int
	SSOEnabled        bool
	CustomBranding    BrandingLevel
	// AuditQueryWindowDays is how far back a tenant admin may query the
	// audit log (HLD §6.6: Starter 365 / Pro 1095 / Enterprise 2555). Read
	// by the Audit Log Service from CAT-I2; it gates the query UI only,
	// never retention (LLD §4.2, CAT-D15).
	AuditQueryWindowDays int
	// FeatureSet is the baseline entitlement flags. Effective per-tenant
	// value = FeatureSet ⊕ Core's tenants.feature_flags override delta
	// (PLAN-6, computed exclusively in Core at I-8 read time — LLD §4.6).
	// This service owns the left operand only. Keys must not contain "."
	// (dotted keys are rollout-flag style, not paid-feature grants — CD-45).
	FeatureSet map[string]any
	// ModelTier is a catalog grant consumed by the Entitlements service and
	// rendered into the Model Gateway allow-list. Valid values: "basic",
	// "standard", "premium". The list of models per tier is owned by the LLM
	// team; Catalog only holds the tier label (CD-41).
	ModelTier     string
	RecordVersion int64
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// PlanPatch is the partial-update payload for CAT-5.
type PlanPatch struct {
	DisplayName           *string
	WorkflowTemplateLimit **int // double pointer distinguishes "unset" from "set to nil (unlimited)"
	TenderLimit           **int
	// LLMTokenQuotaMonthly: nil **int64 = absent (no SET), →nil *int64 = unlimited, →*int64→n = cap (must be > 0).
	LLMTokenQuotaMonthly **int64
	// APIRequestBudgetMonthly: nil **int64 = absent (no SET), →nil *int64 = unlimited, →*int64→n = cap (must be > 0).
	APIRequestBudgetMonthly **int64
	// APIRateLimitRPS: nil *int = absent (no SET), non-nil = new value (must be > 0 and ≤ ceiling).
	// Sending null via the API is rejected — RPS is always a finite value.
	APIRateLimitRPS      *int
	TrialDurationDays    *int
	SSOEnabled           *bool
	CustomBranding       *BrandingLevel
	AuditQueryWindowDays *int
	FeatureSet           map[string]any
	// ModelTier: nil = absent (no SET); non-nil = new value (must be basic/standard/premium).
	// Sending null via the API is rejected — ModelTier is always a finite string (CD-41).
	ModelTier *string

	RecordVersion int64
}
