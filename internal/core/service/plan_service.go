package service

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/port"
)

// defaultPlansCacheTTL is LLD §6's cat:plans TTL default. Externalized via
// CATALOG_TTL_SECONDS (LLD §12) — see WithCacheTTL.
const defaultPlansCacheTTL = 60 * time.Second

// PlanService implements CAT-4, CAT-5, and the listing half of CAT-I2.
// Every write method assumes the handler-layer platform_operator gate
// (LLD §10) has already run. This service never reads or writes
// tenants.feature_flags (Core's override delta) and computes no
// "effective" value — that merge happens exclusively in Core at I-8 read
// time (LLD §4.6, PLAN-6). This service owns the baseline only.
type PlanService struct {
	repo     port.PlanRepository
	cache    port.Cache
	cacheTTL time.Duration
	// notifier is optional (defaults to nil / no-op). When wired with an SNS
	// implementation it publishes PlanCatalogChanged after every successful
	// CAT-5 write so consumers (iam-org-membership) can immediately clear
	// their om:plans cache instead of waiting for TTL expiry.
	notifier port.EventNotifier
	// logger is optional. When set, cache-write failures are surfaced as
	// WARN-level structured log lines so operators can detect a degraded
	// write-path without waiting for cache-miss rate to spike in dashboards.
	logger port.Logger
}

func NewPlanService(repo port.PlanRepository, cache port.Cache) *PlanService {
	return &PlanService{repo: repo, cache: cache, cacheTTL: defaultPlansCacheTTL}
}

// WithLogger injects the structured logger used to surface advisory cache
// write failures. Safe to call with nil (no-op).
func (s *PlanService) WithLogger(l port.Logger) *PlanService {
	s.logger = l
	return s
}

// WithEventNotifier injects an EventNotifier so PlanService can publish
// PlanCatalogChanged after every successful CAT-5 write. Safe to call with
// nil (no-op — cache TTL self-heals within 60s).
func (s *PlanService) WithEventNotifier(n port.EventNotifier) *PlanService {
	if n != nil {
		s.notifier = n
	}
	return s
}

// WithCacheTTL overrides the cat:plans TTL (default 60s, see
// defaultPlansCacheTTL). Ignored if d <= 0.
func (s *PlanService) WithCacheTTL(d time.Duration) *PlanService {
	if d > 0 {
		s.cacheTTL = d
	}
	return s
}

// List serves CAT-4 (operator list) and CAT-I2 (internal bulk). The full
// three-tier catalog is read-through cached at cat:plans (LLD §6).
func (s *PlanService) List(ctx context.Context) ([]domain.Plan, error) {
	if s.cache != nil {
		if raw, err := s.cache.Get(ctx, "cat:plans"); err == nil && raw != nil {
			var cached []domain.Plan
			if jerr := json.Unmarshal(raw, &cached); jerr == nil {
				return cached, nil
			}
		}
	}
	all, err := s.repo.List(ctx)
	if err != nil {
		return nil, err
	}
	if s.cache != nil {
		if raw, jerr := json.Marshal(all); jerr == nil {
			if setErr := s.cache.Set(ctx, "cat:plans", raw, s.cacheTTL); setErr != nil && s.logger != nil {
				s.logger.Warn("cat:plans cache set failed — next read will fall through to Postgres",
					map[string]interface{}{"error": setErr.Error()})
			}
		}
	}
	return all, nil
}

// GetByCode serves CAT-4's single-plan read. Not cache-fronted (LLD §6
// only names the whole-catalog key); falls straight through to Postgres.
func (s *PlanService) GetByCode(ctx context.Context, code domain.TenantPlan) (*domain.Plan, error) {
	switch code {
	case domain.PlanStarter, domain.PlanPro, domain.PlanEnterprise:
	default:
		return nil, domain.NewError(domain.ErrPlanNotFound, "plan not found")
	}
	return s.repo.FindByCode(ctx, code)
}

// Patch is CAT-5 — edit plan entitlements (PATCH-only, PLAN-4). Mirrors
// the DB CHECK constraints at the service layer so invalid values surface
// as 400 validation_error rather than a 500 from a raw CHECK violation.
func (s *PlanService) Patch(ctx context.Context, code domain.TenantPlan, patch *domain.PlanPatch) (*domain.Plan, error) {
	switch code {
	case domain.PlanStarter, domain.PlanPro, domain.PlanEnterprise:
	default:
		return nil, domain.NewError(domain.ErrPlanNotFound, "plan not found")
	}
	if patch.DisplayName == nil &&
		patch.WorkflowTemplateLimit == nil &&
		patch.TenderLimit == nil &&
		patch.TrialDurationDays == nil &&
		patch.SSOEnabled == nil &&
		patch.CustomBranding == nil &&
		patch.AuditQueryWindowDays == nil &&
		patch.FeatureSet == nil {
		return nil, domain.NewError(domain.ErrNoMutableField, "at least one field must be provided").
			WithDetails(map[string]any{"code": "no_mutable_field"})
	}
	if patch.DisplayName != nil && strings.TrimSpace(*patch.DisplayName) == "" {
		return nil, domain.NewError(domain.ErrValidation, "display_name must not be empty")
	}
	if patch.WorkflowTemplateLimit != nil && *patch.WorkflowTemplateLimit != nil && **patch.WorkflowTemplateLimit < 0 {
		return nil, domain.NewError(domain.ErrValidation, "workflow_template_limit must be >= 0")
	}
	if patch.TenderLimit != nil && *patch.TenderLimit != nil && **patch.TenderLimit < 0 {
		return nil, domain.NewError(domain.ErrValidation, "tender_limit must be >= 0")
	}
	if patch.TrialDurationDays != nil && *patch.TrialDurationDays < 0 {
		return nil, domain.NewError(domain.ErrValidation, "trial_duration_days must be >= 0")
	}
	if patch.AuditQueryWindowDays != nil && *patch.AuditQueryWindowDays < 1 {
		return nil, domain.NewError(domain.ErrValidation, "audit_query_window_days must be >= 1")
	}
	if patch.CustomBranding != nil {
		switch *patch.CustomBranding {
		case domain.BrandingNone, domain.BrandingLogo:
		default:
			return nil, domain.NewError(domain.ErrValidation, "custom_branding must be one of: none, logo")
		}
	}
	// PLAN-6(d): feature_set values must be scalars — no nested
	// objects/arrays, the same defense O-4's allow-list check applies to
	// Core's tenants.feature_flags override delta (LLD §4.6). Distinct 400
	// invalid_feature_value (LLD §17), not the generic
	// validation_error — a client needs to distinguish "malformed request"
	// from "this specific key's value is the wrong shape".
	for k, v := range patch.FeatureSet {
		switch v.(type) {
		case string, bool, float64, int, int64, nil:
		default:
			return nil, domain.NewError(domain.ErrInvalidFeatureValue, "feature_set values must be scalars").
				WithDetails(map[string]any{"key": k})
		}
	}
	// record_version starts at 1 in the DB (DEFAULT 1 in DDL). A zero value
	// means the client omitted the field; surface a clear 400 instead of a
	// misleading 409 optimistic_lock_conflict.
	if patch.RecordVersion == 0 {
		return nil, domain.NewError(domain.ErrValidation, "record_version is required and must be >= 1")
	}
	p, err := s.repo.Update(ctx, code, patch)
	if err != nil {
		return nil, err
	}
	if s.cache != nil {
		_ = s.cache.Delete(ctx, "cat:plans")
	}
	// Notify downstream consumers so they can clear om:plans immediately
	// instead of waiting for the 600s TTL to expire. Best-effort — a missed
	// notification self-heals within the cat:plans 60s TTL.
	s.notify(ctx, string(code))
	return p, nil
}

// notify fires a PlanCatalogChanged event notification. Always best-effort —
// never propagates errors to the caller, but logs a Warn so operators can
// detect a non-noop publish failure without waiting for the cache-miss rate.
func (s *PlanService) notify(ctx context.Context, code string) {
	if s.notifier == nil {
		return
	}
	if err := s.notifier.NotifyPlanChanged(ctx, code); err != nil && s.logger != nil {
		s.logger.Warn("PlanCatalogChanged publish failed — cache consumers will self-heal on TTL",
			map[string]interface{}{"plan_code": code, "error": err.Error()})
	}
}
