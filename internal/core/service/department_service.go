package service

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2/pkg/pgcommon"
	"github.com/google/uuid"
)

// defaultDepartmentsCacheTTL is LLD §6's cat:departments TTL default — short
// because this service's own DB is the true source; the cache mainly
// shields read replicas from GET /api/v1/departments traffic, not a
// freshness guarantee for consumers (those get their own longer-TTL
// om:departments key, populated from CAT-I1, per §6). Externalized via
// CATALOG_TTL_SECONDS (LLD §12) — see WithCacheTTL.
const defaultDepartmentsCacheTTL = 60 * time.Second

// DepartmentService implements CAT-1, CAT-2, CAT-3, CAT-6, CAT-7, and the
// listing half of CAT-I1. Every write method assumes the handler-layer
// platform_operator gate (LLD §10) has already run.
type DepartmentService struct {
	repo     port.DepartmentRepository
	cache    port.Cache
	cacheTTL time.Duration
	// notifier is optional (defaults to NoopEventNotifier). When wired with
	// an SNS implementation it publishes DepartmentCatalogChanged after every
	// successful CAT-1 or CAT-2 write so consumers can immediately clear
	// their om:departments / gm:departments caches (Gap-12 fix).
	notifier port.EventNotifier
	// logger is optional. When set, cache-write failures are surfaced as
	// WARN-level structured log lines so operators can detect a degraded
	// write-path without waiting for cache-miss rate to spike in dashboards.
	logger port.Logger
}

func NewDepartmentService(repo port.DepartmentRepository, cache port.Cache) *DepartmentService {
	return &DepartmentService{repo: repo, cache: cache, cacheTTL: defaultDepartmentsCacheTTL}
}

// WithLogger injects the structured logger used to surface advisory cache
// write failures. Safe to call with nil (no-op).
func (s *DepartmentService) WithLogger(l port.Logger) *DepartmentService {
	s.logger = l
	return s
}

// WithEventNotifier injects an EventNotifier. If not called the service uses
// a no-op notifier and publishes nothing. Safe to call with nil (no-op).
func (s *DepartmentService) WithEventNotifier(n port.EventNotifier) *DepartmentService {
	if n != nil {
		s.notifier = n
	}
	return s
}

// WithCacheTTL overrides the cat:departments TTL (default 60s, see
// defaultDepartmentsCacheTTL). Ignored if d <= 0.
func (s *DepartmentService) WithCacheTTL(d time.Duration) *DepartmentService {
	if d > 0 {
		s.cacheTTL = d
	}
	return s
}

// List serves CAT-6 (public) and CAT-I1 (internal bulk, activeOnly=false).
// The full catalog is read-through cached at cat:departments (LLD §6);
// activeOnly filtering is applied in-memory after a cache hit so both
// callers share one cache entry.
func (s *DepartmentService) List(ctx context.Context, activeOnly bool) ([]domain.Department, error) {
	all, err := s.listAllCached(ctx)
	if err != nil {
		return nil, err
	}
	if !activeOnly {
		return all, nil
	}
	out := make([]domain.Department, 0, len(all))
	for _, d := range all {
		if d.IsActive {
			out = append(out, d)
		}
	}
	return out, nil
}

func (s *DepartmentService) listAllCached(ctx context.Context) ([]domain.Department, error) {
	if s.cache != nil {
		if raw, err := s.cache.Get(ctx, "cat:departments"); err == nil && raw != nil {
			var cached []domain.Department
			if jerr := json.Unmarshal(raw, &cached); jerr == nil {
				return cached, nil
			}
		}
	}
	all, err := s.repo.List(ctx, false)
	if err != nil {
		return nil, err
	}
	if s.cache != nil {
		if raw, jerr := json.Marshal(all); jerr == nil {
			if setErr := s.cache.Set(ctx, "cat:departments", raw, s.cacheTTL); setErr != nil && s.logger != nil {
				s.logger.Warn("cat:departments cache set failed — next read will fall through to Postgres",
					map[string]interface{}{"error": setErr.Error()})
			}
		}
	}
	return all, nil
}

// Get serves CAT-7 — single department read. Not cache-fronted (LLD §6
// only names the whole-catalog key); falls straight through to Postgres,
// which is CAT-FAIL-1's source of truth regardless.
func (s *DepartmentService) Get(ctx context.Context, id uuid.UUID) (*domain.Department, error) {
	return s.repo.FindByID(ctx, id)
}

// Create is CAT-1 — add a global-catalog department.
func (s *DepartmentService) Create(ctx context.Context, code, name string, isSystem bool) (*domain.Department, error) {
	if strings.TrimSpace(code) == "" || strings.TrimSpace(name) == "" {
		return nil, domain.NewError(domain.ErrValidation, "code and name are required")
	}
	if err := domain.ValidateDepartmentCode(code); err != nil {
		return nil, err
	}
	name, err := domain.NormalizeDisplayName("name", name)
	if err != nil {
		return nil, err
	}
	d, err := s.repo.Insert(ctx, &domain.Department{
		Code:     code,
		Name:     name,
		IsSystem: isSystem,
		IsActive: true,
	})
	if err != nil {
		return nil, err
	}
	s.invalidateCache(ctx)
	// Gap-12 fix: notify downstream consumers so they can clear their own
	// om:departments/gm:departments caches immediately instead of waiting
	// for the ~10 min TTL chain to expire. Failure is best-effort — a
	// missed notification is self-healing within 60s via the cat:departments TTL.
	s.notify(ctx, d.ID.String(), d.Code, port.DepartmentCreated)
	return d, nil
}

// Patch is CAT-2 — update name or is_active (code + is_system immutable).
func (s *DepartmentService) Patch(ctx context.Context, id uuid.UUID, name *string, isActive *bool, expectedVersion int64) (*domain.Department, error) {
	if name == nil && isActive == nil {
		return nil, domain.NewError(domain.ErrNoMutableField, "at least one of name or is_active must be provided").
			WithDetails(map[string]any{"code": "no_mutable_field"})
	}
	if name != nil {
		n, err := domain.NormalizeDisplayName("name", *name)
		if err != nil {
			return nil, err
		}
		name = &n
	}
	// record_version starts at 1 in the DB (DEFAULT 1 in DDL). A zero value
	// means the client omitted the field; rather than silently returning a
	// misleading 409 optimistic_lock_conflict, surface a clear 400 instead.
	if expectedVersion == 0 {
		return nil, domain.NewError(domain.ErrValidation, "record_version is required and must be >= 1")
	}
	// D-7/D-9 (system dept retirement) is blocked at the DB level by
	// chk_system_department_active — surfaces as a CHECK violation which
	// bubbles up as a raw error. Map it explicitly here for a clean 422.
	// Both branches below match on pgcommon.IsCheckViolation (SQLSTATE
	// 23514) + ConstraintName, not a hand-rolled substring search over the
	// raw error message — chk_system_department_active is a real CHECK
	// constraint; chk_system_department_name_immutable is a synthetic
	// constraint name a trigger's RAISE EXCEPTION attaches for exactly this
	// matching purpose (it can't be a real CHECK since it compares OLD vs
	// NEW column values, which CHECK can't express).
	d, err := s.repo.Update(ctx, id, name, isActive, expectedVersion)
	if err != nil {
		if pgcommon.IsCheckViolation(err) {
			switch pgcommon.ConstraintName(err) {
			case "chk_system_department_active":
				return nil, domain.NewError(domain.ErrSystemDepartmentCannotBeRetired, "system department cannot be retired")
			case "chk_system_department_name_immutable":
				// D-11: renaming a system department is a distinct 422 from
				// the handler-level field_immutable check on code/is_system
				// in the body (LLD §5.3/§17) — this is a rule about *which*
				// department (is_system=true), not about which field was sent.
				return nil, domain.NewError(domain.ErrSystemNameImmutable, "system department name is immutable").
					WithDetails(map[string]any{"field": "name"})
			}
		}
		return nil, err
	}
	s.invalidateCache(ctx)
	// Gap-12 fix: notify downstream consumers (best-effort).
	changeType := port.DepartmentRenamed
	if isActive != nil && !*isActive {
		changeType = port.DepartmentRetired
	}
	s.notify(ctx, d.ID.String(), d.Code, changeType)
	return d, nil
}

// DeleteBlocked is CAT-3 — always returns the 405 method_not_allowed domain
// error (D-4/OP-3: departments are never hard-deleted, regardless of
// is_system; retire via CAT-2 is_active=false). Unconditional — unlike
// iam-org-membership's conditional 422 cannot_delete_system_department
// (blocks only is_system=true departments), this service blocks DELETE
// entirely, so 405 (the method itself is disallowed) is the correct status,
// not a 422 domain-rule check.
func (s *DepartmentService) DeleteBlocked() error {
	return domain.NewError(domain.ErrMethodNotAllowed, "departments cannot be deleted; retire via is_active=false")
}

func (s *DepartmentService) invalidateCache(ctx context.Context) {
	invalidateCatalogKey(ctx, s.cache, "cat:departments", s.logger)
}

// eventPublishTimeout bounds the DepartmentCatalogChanged publish. It runs
// after the write committed, inside the CAT-1/CAT-2 request, so a hung SNS
// call would otherwise hold the response for the whole 30 s request deadline.
const eventPublishTimeout = 3 * time.Second

// notify fires a DepartmentCatalogChanged event notification (Gap-12 fix).
// Always best-effort — never propagates errors to the caller (the
// cat:departments TTL is the correctness backstop, CAT-D7) — but a failure
// is logged. Detached from the request's cancellation, so a client that
// disconnects after the commit does not drop the event, and bounded by
// eventPublishTimeout.
func (s *DepartmentService) notify(ctx context.Context, id, code string, changeType port.DepartmentChangeType) {
	if s.notifier == nil {
		return
	}
	pubCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), eventPublishTimeout)
	defer cancel()
	if err := s.notifier.NotifyDepartmentChanged(pubCtx, id, code, changeType); err != nil && s.logger != nil {
		s.logger.Warn("DepartmentCatalogChanged publish failed — consumers refresh on cache TTL instead",
			map[string]interface{}{"department_id": id, "code": code, "change_type": string(changeType), "error": err.Error()})
	}
}
