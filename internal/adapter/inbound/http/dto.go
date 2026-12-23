package http

import "github.com/google/uuid"

// ── Roles (CAT-R1, CAT-R2, CAT-R3, CAT-R4, CAT-I3) ──────────────────────────

// RoleCreateRequest is CAT-R1's request body.
type RoleCreateRequest struct {
	Name        string `json:"name" binding:"required"`
	DisplayName string `json:"display_name" binding:"required"`
	RequiresMFA bool   `json:"requires_mfa"`
}

// RolePatchRequest is CAT-R3's request body. All fields optional.
type RolePatchRequest struct {
	DisplayName *string `json:"display_name,omitempty"`
	RequiresMFA *bool   `json:"requires_mfa,omitempty"`
	IsActive    *bool   `json:"is_active,omitempty"`
}

// RoleResponse is the wire shape for CAT-R2 (tenant-facing).
type RoleResponse struct {
	ID                uuid.UUID  `json:"id"`
	Name              string     `json:"name"`
	DisplayName       string     `json:"display_name"`
	TenantID          *uuid.UUID `json:"tenant_id"`
	RequiresMFA       bool       `json:"requires_mfa"`
	IsActive          bool       `json:"is_active"`
	IsAssignable      bool       `json:"is_assignable"`
	IsPlatformDefault bool       `json:"is_platform_default"`
}

// RoleListResponse wraps CAT-R2's list payload.
type RoleListResponse struct {
	Roles []RoleResponse `json:"roles"`
}

// InternalRoleResponse is the wire shape for CAT-I3 (mesh-only).
type InternalRoleResponse struct {
	ID           uuid.UUID  `json:"id"`
	Name         string     `json:"name"`
	DisplayName  string     `json:"display_name"`
	TenantID     *uuid.UUID `json:"tenant_id"`
	RequiresMFA  bool       `json:"requires_mfa"`
	IsActive     bool       `json:"is_active"`
	IsAssignable bool       `json:"is_assignable"`
}

// InternalRolesResponse is CAT-I3's bulk-read response shape.
type InternalRolesResponse struct {
	Roles []InternalRoleResponse `json:"roles"`
}

// ── Departments (CAT-1, CAT-2, CAT-6, CAT-7) ─────────────────────────────

// DepartmentCreateRequest is CAT-1's request body.
type DepartmentCreateRequest struct {
	Code     string `json:"code" binding:"required"`
	Name     string `json:"name" binding:"required"`
	IsSystem bool   `json:"is_system"`
}

// DepartmentPatchRequest is CAT-2's request body.
type DepartmentPatchRequest struct {
	Name          *string `json:"name,omitempty"`
	IsActive      *bool   `json:"is_active,omitempty"`
	RecordVersion int64   `json:"record_version"`
}

// DepartmentResponse is the wire shape for a single department, used by
// CAT-1, CAT-2, CAT-6, CAT-7, and (embedded in a list) CAT-I1.
// Gap-10 fix: ID changed from string to uuid.UUID — marshals to the same
// UUID string format but gives callers a strongly-typed field to decode into.
type DepartmentResponse struct {
	ID            uuid.UUID `json:"id"`
	Code          string    `json:"code"`
	Name          string    `json:"name"`
	IsSystem      bool      `json:"is_system"`
	IsActive      bool      `json:"is_active"`
	RecordVersion int64     `json:"record_version"`
}

// DepartmentListResponse wraps CAT-6's public list payload.
type DepartmentListResponse struct {
	Items []DepartmentResponse `json:"items"`
}

// InternalDepartmentsResponse is CAT-I1's bulk-read response shape (LLD §5.4).
type InternalDepartmentsResponse struct {
	Departments []DepartmentResponse `json:"departments"`
	AsOf        string               `json:"as_of"`
}

// ── Plans (CAT-4, CAT-5) ──────────────────────────────────────────────────

// TrialProfileResponse is the wire shape for one plan_trial_profiles row
// (CD-51). A null limit means "inherit the parent plan's value" — different
// semantics from plans where null means unlimited.
type TrialProfileResponse struct {
	WorkflowTemplateLimit   *int   `json:"workflow_template_limit" extensions:"x-nullable=true"`
	TenderLimit             *int   `json:"tender_limit" extensions:"x-nullable=true"`
	LLMTokenQuotaMonthly    *int64 `json:"llm_token_quota_monthly" extensions:"x-nullable=true"`
	APIRequestBudgetMonthly *int64 `json:"api_request_budget_monthly" extensions:"x-nullable=true"`
	APIRateLimitRPS         *int   `json:"api_rate_limit_rps" extensions:"x-nullable=true"`
	RecordVersion           int64  `json:"record_version"`
}

// TrialProfilePatchRequest is CAT-5a's request body. All limit fields accept
// null (= inherit plan value) or a positive integer; omit to leave unchanged.
// This struct is the Swagger-doc shape; the handler parses via json.RawMessage.
type TrialProfilePatchRequest struct {
	WorkflowTemplateLimit   *int   `json:"workflow_template_limit,omitempty" extensions:"x-nullable=true"`
	TenderLimit             *int   `json:"tender_limit,omitempty" extensions:"x-nullable=true"`
	LLMTokenQuotaMonthly    *int64 `json:"llm_token_quota_monthly,omitempty" extensions:"x-nullable=true"`
	APIRequestBudgetMonthly *int64 `json:"api_request_budget_monthly,omitempty" extensions:"x-nullable=true"`
	APIRateLimitRPS         *int   `json:"api_rate_limit_rps,omitempty" extensions:"x-nullable=true"`
	RecordVersion           int64  `json:"record_version"`
}

// PlanResponse is the wire shape for a single plan.
type PlanResponse struct {
	Code                  string `json:"code" enums:"starter,pro,enterprise"`
	DisplayName           string `json:"display_name"`
	WorkflowTemplateLimit *int   `json:"workflow_template_limit" extensions:"x-nullable=true"`
	// TenderLimit is the maximum number of concurrent active tenders (tenders with an assigned workflow).
	// Null means unlimited. Known as concurrent_tender_limit in the Entitlements service and Commercial HLD §6.2/§7.3 (CD-16b mapping).
	TenderLimit             *int           `json:"tender_limit" extensions:"x-nullable=true"`
	LLMTokenQuotaMonthly    *int64         `json:"llm_token_quota_monthly" extensions:"x-nullable=true"`
	APIRequestBudgetMonthly *int64         `json:"api_request_budget_monthly" extensions:"x-nullable=true"`
	APIRateLimitRPS         int            `json:"api_rate_limit_rps"`
	TrialDurationDays       int            `json:"trial_duration_days"`
	SSOEnabled              bool           `json:"sso_enabled"`
	CustomBranding          string         `json:"custom_branding" enums:"none,logo"`
	AuditQueryWindowDays    int            `json:"audit_query_window_days" example:"365"`
	FeatureSet              map[string]any `json:"feature_set"`
	// ModelTier is a catalog grant consumed by Entitlements and rendered into the
	// Model Gateway allow-list (CD-41). The list of models per tier is owned by
	// the LLM team; Catalog only holds the tier label.
	ModelTier string `json:"model_tier" enums:"basic,standard,premium"`
	// TrialProfiles is included in every plan read: CAT-I2, CAT-I2a and both
	// CAT-4 forms. Null limit values mean "inherit the plan's own value" (CD-51).
	TrialProfiles map[string]TrialProfileResponse `json:"trial_profiles,omitempty"`
	RecordVersion int64                           `json:"record_version"`
}

// PlansListResponse wraps CAT-4's list payload.
type PlansListResponse struct {
	Items []PlanResponse `json:"items"`
}

// PlanPatchRequest is CAT-5's request body. WorkflowTemplateLimit/TenderLimit/
// LLMTokenQuotaMonthly/APIRequestBudgetMonthly accept null (= unlimited) or a
// positive integer (>0); omit to leave unchanged. APIRateLimitRPS and ModelTier
// accept a value only — null is rejected for both. The handler parses nullable
// fields via json.RawMessage to distinguish absent/null/value; this struct is
// the Swagger-doc shape only.
type PlanPatchRequest struct {
	DisplayName             *string        `json:"display_name,omitempty"`
	WorkflowTemplateLimit   *int           `json:"workflow_template_limit,omitempty" extensions:"x-nullable=true"`
	TenderLimit             *int           `json:"tender_limit,omitempty" extensions:"x-nullable=true"`
	LLMTokenQuotaMonthly    *int64         `json:"llm_token_quota_monthly,omitempty" extensions:"x-nullable=true"`
	APIRequestBudgetMonthly *int64         `json:"api_request_budget_monthly,omitempty" extensions:"x-nullable=true"`
	APIRateLimitRPS         *int           `json:"api_rate_limit_rps,omitempty" minimum:"1"`
	TrialDurationDays       *int           `json:"trial_duration_days,omitempty"`
	SSOEnabled              *bool          `json:"sso_enabled,omitempty"`
	CustomBranding          *string        `json:"custom_branding,omitempty" enums:"none,logo"`
	AuditQueryWindowDays    *int           `json:"audit_query_window_days,omitempty" minimum:"1"`
	FeatureSet              map[string]any `json:"feature_set,omitempty"`
	// ModelTier accepts "basic", "standard", or "premium"; null is rejected (CD-41).
	ModelTier     *string `json:"model_tier,omitempty" enums:"basic,standard,premium"`
	RecordVersion int64   `json:"record_version"`
}

// InternalPlansResponse is CAT-I2's bulk-read response shape (LLD §5.4).
//
// RecordVersions maps each plan code to its plans-table record_version. It
// reflects only the top-level plans row; a CAT-5a trial-profile patch does
// NOT increment a plan's record_version. Consumers that need to detect
// trial-profile changes must rely on the PlanCatalogChanged SNS event (which
// CAT-5a publishes) rather than polling RecordVersions.
type InternalPlansResponse struct {
	Plans          []PlanResponse   `json:"plans"`
	RecordVersions map[string]int64 `json:"record_versions"`
}
