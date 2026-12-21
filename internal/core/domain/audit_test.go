package domain

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	auditT0  = time.Date(2026, 9, 24, 10, 0, 0, 0, time.UTC)
	auditT1  = auditT0.Add(time.Minute)
	operator = uuid.MustParse("11111111-1111-1111-1111-111111111111")
	auditReq = AuditRequest{ActorID: operator, IPAddress: "203.0.113.7", UserAgent: "ops-cli/1.0", TraceID: "abc123"}
)

func intPtr(n int) *int { return &n }

func TestAuditKey_StablePerChangeAndDistinctAcrossChanges(t *testing.T) {
	id := uuid.New().String()
	k := AuditKey("departments", id, 3, auditT0)
	assert.Equal(t, k, AuditKey("departments", id, 3, auditT0.In(time.FixedZone("x", 3600))), "same change, any time zone: same key")
	assert.Equal(t, uuid.Version(5), k.Version())
	assert.NotEqual(t, k, AuditKey("departments", id, 4, auditT0), "each record_version is a distinct change")
	assert.NotEqual(t, k, AuditKey("plans", id, 3, auditT0), "table is part of the key")
	// After a restore to an older backup, record_version repeats but
	// updated_at does not: the new change must not collide with the old one.
	assert.NotEqual(t, k, AuditKey("departments", id, 3, auditT0.Add(time.Microsecond)))
}

func TestDepartmentCreatedAudit(t *testing.T) {
	d := &Department{ID: uuid.New(), Code: "OPS", Name: "Ops", IsActive: true, RecordVersion: 1, CreatedAt: auditT0}
	e := DepartmentCreatedAudit(d, auditReq)
	require.NotNil(t, e)
	assert.Equal(t, AuditEntryDepartmentCreated, e.EntryType)
	assert.Equal(t, AuditSourceDepartmentCreated, e.SourceEventType)
	assert.Equal(t, AuditActionCreate, e.Action)
	assert.Equal(t, AuditSourceService, e.SourceService)
	assert.Equal(t, AuditActor{Type: AuditActorUser, ID: operator.String()}, e.Actor)
	assert.Equal(t, &AuditTarget{Type: "department", ID: d.ID.String()}, e.Target)
	assert.Equal(t, auditT0, e.OccurredAt)
	assert.Equal(t, "203.0.113.7", e.IPAddress)
	assert.Equal(t, "ops-cli/1.0", e.UserAgent)
	assert.Equal(t, "abc123", e.TraceID)
	assert.JSONEq(t, `{"code":"OPS","name":"Ops","is_system":false,"is_active":true,"record_version":1}`, string(e.Metadata))
}

func TestAudit_NoOperatorIdentityRecordsIAMSystem(t *testing.T) {
	d := &Department{ID: uuid.New(), CreatedAt: auditT0.In(time.FixedZone("x", 3600))}
	e := DepartmentCreatedAudit(d, AuditRequest{})
	assert.Equal(t, AuditActor{Type: AuditActorIAMSystem, ID: SystemActorID}, e.Actor)
	assert.Equal(t, time.UTC, e.OccurredAt.Location(), "occurred_at is normalised to UTC")
}

func TestDepartmentUpdatedAudit_RenameAndRetire(t *testing.T) {
	before := &Department{ID: uuid.New(), Code: "OPS", Name: "Ops", IsActive: true, RecordVersion: 2}
	after := *before
	after.Name, after.IsActive, after.RecordVersion, after.UpdatedAt = "Operations", false, 3, auditT1

	e := DepartmentUpdatedAudit(before, &after, auditReq)
	require.NotNil(t, e)
	assert.Equal(t, AuditEntryDepartmentUpdated, e.EntryType)
	assert.Equal(t, AuditSourceDepartmentUpdated, e.SourceEventType)
	assert.Equal(t, AuditActionUpdate, e.Action)
	assert.Equal(t, auditT1, e.OccurredAt)
	assert.JSONEq(t, `{
		"code":"OPS",
		"changes":{"name":{"from":"Ops","to":"Operations"},"is_active":{"from":true,"to":false}},
		"record_version":3
	}`, string(e.Metadata))
}

func TestDepartmentUpdatedAudit_NoChangeIsNil(t *testing.T) {
	d := &Department{ID: uuid.New(), Name: "Ops", IsActive: true}
	assert.Nil(t, DepartmentUpdatedAudit(d, d, auditReq))
}

func TestPlanUpdatedAudit_DiffsEveryFieldAndFeatureSetPerKey(t *testing.T) {
	before := &Plan{
		Code: PlanPro, DisplayName: "Pro", WorkflowTemplateLimit: intPtr(50), TenderLimit: nil,
		TrialDurationDays: 30, SSOEnabled: false, CustomBranding: BrandingNone, AuditQueryWindowDays: 1095,
		FeatureSet: map[string]any{"kept": true, "changed": "a", "removed": 1.0}, RecordVersion: 4,
	}
	after := &Plan{
		Code: PlanPro, DisplayName: "Pro+", WorkflowTemplateLimit: nil, TenderLimit: intPtr(100),
		TrialDurationDays: 14, SSOEnabled: true, CustomBranding: BrandingLogo, AuditQueryWindowDays: 2555,
		FeatureSet: map[string]any{"kept": true, "changed": "b", "added": false}, RecordVersion: 5, UpdatedAt: auditT1,
	}
	e := PlanUpdatedAudit(before, after, auditReq)
	require.NotNil(t, e)
	assert.Equal(t, AuditEntryPlanUpdated, e.EntryType)
	assert.Equal(t, AuditSourcePlanUpdated, e.SourceEventType)
	assert.Equal(t, &AuditTarget{Type: "plan", ID: "pro"}, e.Target)
	assert.Equal(t, auditT1, e.OccurredAt)
	assert.JSONEq(t, `{
		"changes":{
			"display_name":{"from":"Pro","to":"Pro+"},
			"workflow_template_limit":{"from":50,"to":null},
			"tender_limit":{"from":null,"to":100},
			"trial_duration_days":{"from":30,"to":14},
			"sso_enabled":{"from":false,"to":true},
			"custom_branding":{"from":"none","to":"logo"},
			"audit_query_window_days":{"from":1095,"to":2555},
			"feature_set.changed":{"from":"a","to":"b"},
			"feature_set.added":{"from":null,"to":false},
			"feature_set.removed":{"from":1,"to":null}
		},
		"record_version":5
	}`, string(e.Metadata))
}

func TestPlanUpdatedAudit_NoChangeIsNil(t *testing.T) {
	p := &Plan{Code: PlanStarter, DisplayName: "Starter", WorkflowTemplateLimit: intPtr(5), FeatureSet: map[string]any{"x": true}}
	same := *p
	same.WorkflowTemplateLimit = intPtr(5) // equal value, different pointer
	assert.Nil(t, PlanUpdatedAudit(p, &same, auditReq))
}

// AL-5 rejects metadata over 8 KiB permanently; oversized metadata is capped
// so the change still reaches the audit trail.
func TestAuditMetadata_CappedToAL5Limit(t *testing.T) {
	big := &Department{ID: uuid.New(), Code: "BIG", Name: strings.Repeat("n", 9000), RecordVersion: 1}
	e := DepartmentCreatedAudit(big, auditReq)
	assert.JSONEq(t, `{"truncated":true,"record_version":1}`, string(e.Metadata))

	before := &Plan{Code: PlanPro, FeatureSet: map[string]any{}}
	after := &Plan{Code: PlanPro, FeatureSet: map[string]any{"a": strings.Repeat("v", 9000), "b": true}, RecordVersion: 2}
	e = PlanUpdatedAudit(before, after, auditReq)
	assert.JSONEq(t, `{"truncated":true,"record_version":2,"changed_fields":["feature_set.a","feature_set.b"]}`, string(e.Metadata))

	many := map[string]any{}
	for i := 0; i < 1000; i++ {
		many[fmt.Sprintf("flag_with_a_long_descriptive_name_%04d", i)] = true
	}
	e = PlanUpdatedAudit(before, &Plan{Code: PlanPro, FeatureSet: many, RecordVersion: 3}, auditReq)
	assert.JSONEq(t, `{"truncated":true,"record_version":3,"changed_field_count":1000}`, string(e.Metadata))

	small := DepartmentCreatedAudit(&Department{ID: uuid.New(), Code: "S", Name: "s"}, auditReq)
	assert.NotContains(t, string(small.Metadata), "truncated", "metadata within the limit is untouched")
	assert.False(t, metadataFits(map[string]any{"bad": func() {}}), "unencodable metadata never counts as fitting")
}

// CD-19: assert the literal UUID value of CommercialSystemActorID so a typo
// in the constant is caught by the test suite, not discovered at runtime.
func TestCommercialSystemActorID_LiteralUUID(t *testing.T) {
	parsed, err := uuid.Parse(CommercialSystemActorID)
	require.NoError(t, err, "CommercialSystemActorID must be a valid UUID")
	assert.Equal(t, "00000000-0000-0000-0000-0000000000c1", parsed.String(),
		"CommercialSystemActorID must equal the platform-reserved commercial-system UUID")
	// Sanity: must be distinct from the iam-system sentinel (uuid.Nil) and
	// from SystemActorID so principals are never confused.
	assert.NotEqual(t, uuid.Nil, parsed, "must not be uuid.Nil (the iam-system sentinel)")
	assert.NotEqual(t, SystemActorID, CommercialSystemActorID, "must not collide with SystemActorID")
}

// ── Role audit functions (ADR-0009) ──────────────────────────────────────────

func testRole(tenantID *uuid.UUID) *Role {
	id := uuid.New()
	return &Role{
		ID:           id,
		Name:         "director",
		DisplayName:  "Director",
		TenantID:     tenantID,
		RequiresMFA:  true,
		IsActive:     true,
		IsAssignable: true,
		CreatedAt:    auditT0,
		UpdatedAt:    auditT0,
	}
}

func TestRoleCreatedAudit_PlatformDefault(t *testing.T) {
	r := testRole(nil) // nil = platform default
	e := RoleCreatedAudit(r, auditReq)
	require.NotNil(t, e)
	assert.Equal(t, AuditEntryRoleCreated, e.EntryType)
	assert.Equal(t, AuditSourceRoleCreated, e.SourceEventType)
	assert.Equal(t, AuditActionCreate, e.Action)
	assert.Equal(t, AuditSourceService, e.SourceService)
	assert.Equal(t, AuditActor{Type: AuditActorUser, ID: operator.String()}, e.Actor)
	assert.Equal(t, &AuditTarget{Type: "role", ID: r.ID.String()}, e.Target)
	assert.Equal(t, auditT0, e.OccurredAt)
	assert.Equal(t, "203.0.113.7", e.IPAddress)
	assert.Contains(t, string(e.Metadata), `"name":"director"`)
	assert.Contains(t, string(e.Metadata), `"tenant_id":""`)
	assert.Contains(t, string(e.Metadata), `"requires_mfa":true`)
	assert.Contains(t, string(e.Metadata), `"is_assignable":true`)
}

func TestRoleCreatedAudit_TenantCustom(t *testing.T) {
	tenantID := uuid.New()
	r := testRole(&tenantID)
	e := RoleCreatedAudit(r, auditReq)
	require.NotNil(t, e)
	assert.Contains(t, string(e.Metadata), tenantID.String())
}

func TestRoleCreatedAudit_SystemActor_WhenNoOperator(t *testing.T) {
	r := testRole(nil)
	e := RoleCreatedAudit(r, AuditRequest{}) // zero ActorID → iam-system
	assert.Equal(t, AuditActor{Type: AuditActorIAMSystem, ID: SystemActorID}, e.Actor)
}

func TestRoleUpdatedAudit_DisplayNameChange(t *testing.T) {
	before := testRole(nil)
	after := *before
	after.DisplayName = "Lead Director"
	after.UpdatedAt = auditT1

	e := RoleUpdatedAudit(before, &after, auditReq)
	require.NotNil(t, e)
	assert.Equal(t, AuditEntryRoleUpdated, e.EntryType)
	assert.Equal(t, AuditActionUpdate, e.Action)
	assert.Equal(t, auditT1, e.OccurredAt)
	assert.Contains(t, string(e.Metadata), `"display_name"`)
	assert.Contains(t, string(e.Metadata), `"Director"`)
	assert.Contains(t, string(e.Metadata), `"Lead Director"`)
}

func TestRoleUpdatedAudit_RequiresMFAChange(t *testing.T) {
	tenantID := uuid.New()
	before := testRole(&tenantID)
	before.RequiresMFA = false
	after := *before
	after.RequiresMFA = true
	after.UpdatedAt = auditT1

	e := RoleUpdatedAudit(before, &after, auditReq)
	require.NotNil(t, e)
	assert.Contains(t, string(e.Metadata), `"requires_mfa"`)
}

func TestRoleUpdatedAudit_ReactivationAudited(t *testing.T) {
	// is_active false→true (reactivation) must produce an audit entry.
	// Previously RoleUpdatedAudit only diffed display_name and requires_mfa,
	// leaving reactivation silently unaudited. This test ensures full parity
	// with DepartmentUpdatedAudit's is_active tracking.
	tenantID := uuid.New()
	before := testRole(&tenantID)
	before.IsActive = false
	after := *before
	after.IsActive = true
	after.UpdatedAt = auditT1

	e := RoleUpdatedAudit(before, &after, auditReq)
	require.NotNil(t, e, "reactivation must generate an audit entry")
	assert.Equal(t, AuditEntryRoleUpdated, e.EntryType)
	assert.Contains(t, string(e.Metadata), `"is_active"`)
	assert.Contains(t, string(e.Metadata), `"from":false`)
	assert.Contains(t, string(e.Metadata), `"to":true`)
}

func TestRoleUpdatedAudit_NoChangeReturnsNil(t *testing.T) {
	r := testRole(nil)
	// Same display_name, requires_mfa, and is_active — nothing changed.
	assert.Nil(t, RoleUpdatedAudit(r, r, auditReq))
}

func TestRoleRetiredAudit(t *testing.T) {
	tenantID := uuid.New()
	r := testRole(&tenantID)
	r.IsActive = false
	r.UpdatedAt = auditT1

	e := RoleRetiredAudit(r, auditReq)
	require.NotNil(t, e)
	assert.Equal(t, AuditEntryRoleRetired, e.EntryType)
	assert.Equal(t, AuditSourceRoleRetired, e.SourceEventType)
	assert.Equal(t, AuditActionUpdate, e.Action)
	assert.Equal(t, auditT1, e.OccurredAt)
	assert.Equal(t, &AuditTarget{Type: "role", ID: r.ID.String()}, e.Target)
	assert.Contains(t, string(e.Metadata), `"name":"director"`)
	assert.Contains(t, string(e.Metadata), `"is_active":false`)
}
