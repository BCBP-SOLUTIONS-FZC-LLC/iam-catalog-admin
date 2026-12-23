package domain

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"time"

	"github.com/google/uuid"
)

// Audit Log AL-5 direct-write constants (LLD §7.6.1, CAT-D14; Audit LLD
// §5.4/§7.1). The entry types are Audit Log's taxonomy values: Audit Log
// derives the retention tier from them, so this service never picks one.
// The source event types are this service's own entry names, carried as
// AL-5's source_event_type for provenance. They are not SNS events: the
// one SNS event this service publishes is DepartmentCatalogChanged (§7.2).
const (
	AuditEntryDepartmentCreated   = "config.department.created"
	AuditEntryDepartmentUpdated   = "config.department.updated"
	AuditEntryPlanUpdated         = "config.plan.updated"
	AuditEntryTrialProfileUpdated = "config.plan.trial_profile.updated" // CAT-5a (CD-51)

	AuditSourceDepartmentCreated   = "DepartmentCreated"
	AuditSourceDepartmentUpdated   = "DepartmentUpdated"
	AuditSourcePlanUpdated         = "PlanUpdated"
	AuditSourceTrialProfileUpdated = "TrialProfileUpdated" // CAT-5a (CD-51)

	// AuditSourceService is AL-5's source_service for every entry.
	AuditSourceService = "iam-catalog-admin"

	AuditActionCreate = "create"
	AuditActionUpdate = "update"

	AuditActorUser      = "user"
	AuditActorIAMSystem = "iam_system"

	// SystemActorID is the platform-wide reserved iam-system principal
	// (Audit LLD §10.3). Used as the actor when a write carries no
	// operator identity, and as this service's x-user-id toward AL-5.
	SystemActorID = "00000000-0000-0000-0000-0000000000a1"

	// CommercialSystemActorID is the reserved commercial-system principal UUID
	// (CD-19). IdentityBridgeMiddleware maps the literal "commercial-system"
	// x-user-id to this UUID — NOT uuid.Nil — so request logs and any future
	// audit entries record a distinct, identifiable principal rather than the
	// iam-system sentinel. Admitted only on GET /api/v1/internal/plans (CAT-I2).
	CommercialSystemActorID = "00000000-0000-0000-0000-0000000000c1"
)

// auditNamespace roots every AL-5 Idempotency-Key this service mints
// (uuidv5, Audit LLD §18.2).
var auditNamespace = uuid.NewSHA1(uuid.NameSpaceURL, []byte("urn:bcbp:iam-catalog-admin:audit"))

// AuditKey returns the AL-5 Idempotency-Key for the write that left row
// (table, id) at recordVersion, committed at at (the row's updated_at).
// The key is minted once, at enqueue, and stored as the buffer row's id and
// idempotency_key (platform-audit IDFromKey), so every delivery retry reuses
// it. Its format predates platform-audit and is kept verbatim so old and new
// pods agree on it during the as-built adoption (iam-adopters §5.2).
//
// recordVersion alone is not enough. It is unique per change only while
// history moves forward: after a database restore to an older backup, the
// next edit reuses a record_version Audit Log has already recorded, and
// AL-5 would answer that key as a replay (200) and drop the new change.
// updated_at (microsecond now() from the touch_row trigger) never repeats
// across a restore, so it keeps keys unique.
func AuditKey(table, id string, recordVersion int64, at time.Time) uuid.UUID {
	return uuid.NewSHA1(auditNamespace, fmt.Appendf(nil, "%s:%s:%d:%d", table, id, recordVersion, at.UTC().UnixMicro()))
}

// AuditActor is AL-5's actor object.
type AuditActor struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

// AuditTarget is AL-5's target object.
type AuditTarget struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

// AuditRequest is the request-scoped caller information an audit entry
// records. The inbound HTTP adapter attaches it to the request context
// (port.WithAuditRequest); the postgres adapter reads it back when it
// enqueues the entry.
type AuditRequest struct {
	ActorID   uuid.UUID
	IPAddress string
	UserAgent string
	TraceID   string
}

// AuditEntry is one AL-5 request body, minus tenant_id. Every entry this
// service produces is platform-owned (a global catalog change, not a
// tenant's), so the postgres adapter writes tenant_id as platform-audit's
// PlatformTenantID when it enqueues the entry.
type AuditEntry struct {
	EntryType       string          `json:"entry_type"`
	Action          string          `json:"action"`
	Actor           AuditActor      `json:"actor"`
	Target          *AuditTarget    `json:"target,omitempty"`
	OccurredAt      time.Time       `json:"occurred_at"`
	SourceService   string          `json:"source_service"`
	SourceEventType string          `json:"source_event_type"`
	IPAddress       string          `json:"ip_address,omitempty"`
	UserAgent       string          `json:"user_agent,omitempty"`
	TraceID         string          `json:"trace_id,omitempty"`
	Metadata        json.RawMessage `json:"metadata,omitempty"`
}

// change is one field's before/after pair in an entry's metadata.
type change struct {
	From any `json:"from"`
	To   any `json:"to"`
}

func newAuditEntry(entryType, source, action string, target AuditTarget, occurredAt time.Time, req AuditRequest, metadata map[string]any) *AuditEntry {
	actor := AuditActor{Type: AuditActorUser, ID: req.ActorID.String()}
	if req.ActorID == uuid.Nil {
		actor = AuditActor{Type: AuditActorIAMSystem, ID: SystemActorID}
	}
	return &AuditEntry{
		EntryType:       entryType,
		Action:          action,
		Actor:           actor,
		Target:          &target,
		OccurredAt:      occurredAt.UTC(),
		SourceService:   AuditSourceService,
		SourceEventType: source,
		IPAddress:       req.IPAddress,
		UserAgent:       req.UserAgent,
		TraceID:         req.TraceID,
		Metadata:        capMetadata(metadata),
	}
}

// maxAuditMetadataBytes is AL-5's metadata limit (Audit LLD §5.4: "bounded
// ≤ 8 KiB"). Over it, AL-5 answers 422 metadata_too_large, a permanent
// rejection that would leave the change out of the audit trail entirely.
const maxAuditMetadataBytes = 8 << 10

// capMetadata keeps an entry deliverable when its metadata would exceed
// AL-5's limit, e.g. a CAT-5 patch replacing a large feature_set, or a very
// long department name. The before/after values are dropped, and the entry
// records which fields changed (or, if even that list is too long, how
// many), so the change itself still reaches the audit trail.
func capMetadata(m map[string]any) json.RawMessage {
	b, err := json.Marshal(m)
	if err == nil && len(b) <= maxAuditMetadataBytes {
		return json.RawMessage(b)
	}
	out := map[string]any{"truncated": true}
	if v, ok := m["record_version"]; ok {
		out["record_version"] = v
	}
	if changes, ok := m["changes"].(map[string]any); ok {
		fields := make([]string, 0, len(changes))
		for k := range changes {
			fields = append(fields, k)
		}
		sort.Strings(fields)
		out["changed_fields"] = fields
		b2, err2 := json.Marshal(out)
		if err2 != nil || len(b2) > maxAuditMetadataBytes {
			delete(out, "changed_fields")
			out["changed_field_count"] = len(fields)
		}
	}
	b, _ = json.Marshal(out)
	return json.RawMessage(b)
}

func metadataFits(m map[string]any) bool {
	b, err := json.Marshal(m)
	return err == nil && len(b) <= maxAuditMetadataBytes
}

// DepartmentCreatedAudit is CAT-1's entry.
func DepartmentCreatedAudit(after *Department, req AuditRequest) *AuditEntry {
	return newAuditEntry(AuditEntryDepartmentCreated, AuditSourceDepartmentCreated, AuditActionCreate,
		AuditTarget{Type: "department", ID: after.ID.String()}, after.CreatedAt, req,
		map[string]any{
			"code":           after.Code,
			"name":           after.Name,
			"is_system":      after.IsSystem,
			"is_active":      after.IsActive,
			"record_version": after.RecordVersion,
		})
}

// DepartmentUpdatedAudit is CAT-2's entry: renames and retires alike,
// told apart by which keys appear under metadata.changes. Returns nil when
// nothing changed (a PATCH re-sending the current values commits nothing
// and leaves record_version unbumped), so no entry is recorded.
func DepartmentUpdatedAudit(before, after *Department, req AuditRequest) *AuditEntry {
	changes := map[string]any{}
	if before.Name != after.Name {
		changes["name"] = change{before.Name, after.Name}
	}
	if before.IsActive != after.IsActive {
		changes["is_active"] = change{before.IsActive, after.IsActive}
	}
	if len(changes) == 0 {
		return nil
	}
	return newAuditEntry(AuditEntryDepartmentUpdated, AuditSourceDepartmentUpdated, AuditActionUpdate,
		AuditTarget{Type: "department", ID: after.ID.String()}, after.UpdatedAt, req,
		map[string]any{"code": after.Code, "changes": changes, "record_version": after.RecordVersion})
}

// PlanUpdatedAudit is CAT-5's entry. feature_set is diffed per key
// ("feature_set.<key>", nil meaning absent). Returns nil when nothing
// changed, like DepartmentUpdatedAudit.
func PlanUpdatedAudit(before, after *Plan, req AuditRequest) *AuditEntry {
	changes := map[string]any{}
	add := func(field string, from, to any) {
		if !reflect.DeepEqual(from, to) {
			changes[field] = change{from, to}
		}
	}
	add("display_name", before.DisplayName, after.DisplayName)
	add("workflow_template_limit", derefInt(before.WorkflowTemplateLimit), derefInt(after.WorkflowTemplateLimit))
	add("tender_limit", derefInt(before.TenderLimit), derefInt(after.TenderLimit))
	add("llm_token_quota_monthly", derefInt64(before.LLMTokenQuotaMonthly), derefInt64(after.LLMTokenQuotaMonthly))
	add("api_request_budget_monthly", derefInt64(before.APIRequestBudgetMonthly), derefInt64(after.APIRequestBudgetMonthly))
	add("api_rate_limit_rps", before.APIRateLimitRPS, after.APIRateLimitRPS)
	add("trial_duration_days", before.TrialDurationDays, after.TrialDurationDays)
	add("sso_enabled", before.SSOEnabled, after.SSOEnabled)
	add("custom_branding", string(before.CustomBranding), string(after.CustomBranding))
	add("audit_query_window_days", before.AuditQueryWindowDays, after.AuditQueryWindowDays)
	add("model_tier", before.ModelTier, after.ModelTier)
	for k, v := range after.FeatureSet {
		add("feature_set."+k, before.FeatureSet[k], v)
	}
	for k, v := range before.FeatureSet {
		if _, ok := after.FeatureSet[k]; !ok {
			add("feature_set."+k, v, nil)
		}
	}
	if len(changes) == 0 {
		return nil
	}
	return newAuditEntry(AuditEntryPlanUpdated, AuditSourcePlanUpdated, AuditActionUpdate,
		AuditTarget{Type: "plan", ID: string(after.Code)}, after.UpdatedAt, req,
		map[string]any{"changes": changes, "record_version": after.RecordVersion})
}

// TrialProfileUpdatedAudit is CAT-5a's entry (CD-51). Records the before/after
// diff of a trial profile update. Returns nil when nothing changed.
func TrialProfileUpdatedAudit(before, after *TrialProfile, req AuditRequest) *AuditEntry {
	changes := map[string]any{}
	add := func(field string, from, to any) {
		if !reflect.DeepEqual(from, to) {
			changes[field] = change{from, to}
		}
	}
	add("workflow_template_limit", derefInt(before.WorkflowTemplateLimit), derefInt(after.WorkflowTemplateLimit))
	add("tender_limit", derefInt(before.TenderLimit), derefInt(after.TenderLimit))
	add("llm_token_quota_monthly", derefInt64(before.LLMTokenQuotaMonthly), derefInt64(after.LLMTokenQuotaMonthly))
	add("api_request_budget_monthly", derefInt64(before.APIRequestBudgetMonthly), derefInt64(after.APIRequestBudgetMonthly))
	add("api_rate_limit_rps", derefInt(before.APIRateLimitRPS), derefInt(after.APIRateLimitRPS))
	if len(changes) == 0 {
		return nil
	}
	return newAuditEntry(AuditEntryTrialProfileUpdated, AuditSourceTrialProfileUpdated, AuditActionUpdate,
		AuditTarget{Type: "plan_trial_profile", ID: string(after.PlanCode) + ":" + string(after.Profile)},
		after.UpdatedAt, req,
		map[string]any{
			"plan_code":      string(after.PlanCode),
			"profile":        string(after.Profile),
			"changes":        changes,
			"record_version": after.RecordVersion,
		})
}

// Role audit constants (CAT-R1/CAT-R3, ADR-0009 hand-off).
const (
	AuditEntryRoleCreated = "config.role.created"
	AuditEntryRoleUpdated = "config.role.updated"
	AuditEntryRoleRetired = "config.role.retired"

	AuditSourceRoleCreated = "RoleCreated"
	AuditSourceRoleUpdated = "RoleUpdated"
	AuditSourceRoleRetired = "RoleRetired"
)

// RoleCreatedAudit is CAT-R1's audit entry.
func RoleCreatedAudit(after *Role, req AuditRequest) *AuditEntry {
	tenantIDStr := ""
	if after.TenantID != nil {
		tenantIDStr = after.TenantID.String()
	}
	return newAuditEntry(AuditEntryRoleCreated, AuditSourceRoleCreated, AuditActionCreate,
		AuditTarget{Type: "role", ID: after.ID.String()}, after.CreatedAt, req,
		map[string]any{
			"name":          after.Name,
			"display_name":  after.DisplayName,
			"tenant_id":     tenantIDStr,
			"requires_mfa":  after.RequiresMFA,
			"is_active":     after.IsActive,
			"is_assignable": after.IsAssignable,
		})
}

// RoleUpdatedAudit is CAT-R3's entry for non-retire updates (including
// reactivation: is_active false→true). Returns nil when nothing changed.
// Mirrors DepartmentUpdatedAudit's full-field diff so every mutable field
// transition — including reactivation — appears in the audit trail.
func RoleUpdatedAudit(before, after *Role, req AuditRequest) *AuditEntry {
	changes := map[string]any{}
	if before.DisplayName != after.DisplayName {
		changes["display_name"] = change{before.DisplayName, after.DisplayName}
	}
	if before.RequiresMFA != after.RequiresMFA {
		changes["requires_mfa"] = change{before.RequiresMFA, after.RequiresMFA}
	}
	// is_active false→true (reactivation) must be audited. is_active true→false
	// is handled by RoleRetiredAudit; both directions are now fully covered.
	if before.IsActive != after.IsActive {
		changes["is_active"] = change{before.IsActive, after.IsActive}
	}
	if len(changes) == 0 {
		return nil
	}
	return newAuditEntry(AuditEntryRoleUpdated, AuditSourceRoleUpdated, AuditActionUpdate,
		AuditTarget{Type: "role", ID: after.ID.String()}, after.UpdatedAt, req,
		map[string]any{"name": after.Name, "changes": changes})
}

// RoleRetiredAudit is CAT-R3's entry when is_active transitions to false.
func RoleRetiredAudit(after *Role, req AuditRequest) *AuditEntry {
	return newAuditEntry(AuditEntryRoleRetired, AuditSourceRoleRetired, AuditActionUpdate,
		AuditTarget{Type: "role", ID: after.ID.String()}, after.UpdatedAt, req,
		map[string]any{"name": after.Name, "is_active": false})
}

// derefInt maps a nullable int limit to its JSON value: nil (unlimited) or the cap.
func derefInt(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}

// derefInt64 maps a nullable int64 limit (bigint columns) to its JSON value.
func derefInt64(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}
