package postgres

import (
	"context"
	"errors"
	"fmt"

	catmetrics "github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/adapter/outbound/metrics"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-audit/pkg/auditoutbox"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2/pkg/pgcommon"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// RoleRepository implements port.RoleRepository against PostgreSQL through
// platform-pgcommon. All operations use withPool (pgcommon.RunInTx) for
// transaction management. The roles table uses application-level tenant_id
// scoping — no RLS GUC, no record_version, no optimistic locking (see db.go
// package doc for the rationale).
type RoleRepository struct {
	pool  *pgcommon.Pool
	audit *auditoutbox.Enqueuer
}

var _ port.RoleRepository = (*RoleRepository)(nil)

func NewRoleRepository(pool *pgcommon.Pool) *RoleRepository {
	return &RoleRepository{pool: pool, audit: defaultAuditEnqueuer}
}

// WithAuditEnqueuer sets the platform-audit Enqueuer the audited writes
// enqueue through (the composition root's, built from AUDIT_*). Ignored if
// enq is nil.
func (r *RoleRepository) WithAuditEnqueuer(enq *auditoutbox.Enqueuer) *RoleRepository {
	if enq != nil {
		r.audit = enq
	}
	return r
}

const roleSelectColumns = `id, name, display_name, tenant_id, requires_mfa, is_active, is_assignable, created_at, updated_at`

func scanRole(row pgx.Row) (*domain.Role, error) {
	var r domain.Role
	if err := row.Scan(&r.ID, &r.Name, &r.DisplayName, &r.TenantID, &r.RequiresMFA, &r.IsActive, &r.IsAssignable, &r.CreatedAt, &r.UpdatedAt); err != nil {
		return nil, err
	}
	return &r, nil
}

func (r *RoleRepository) List(ctx context.Context, tenantID *uuid.UUID) ([]domain.Role, error) {
	var out []domain.Role
	err := withPool(ctx, r.pool, func(tx pgx.Tx) error {
		var e error
		out, e = roleListFromTx(ctx, tx, tenantID)
		return e
	})
	return out, err
}

func roleListFromTx(ctx context.Context, tx pgx.Tx, tenantID *uuid.UUID) ([]domain.Role, error) {
	var rows pgx.Rows
	var err error
	if tenantID == nil {
		rows, err = tx.Query(ctx,
			`SELECT `+roleSelectColumns+` FROM roles WHERE tenant_id IS NULL ORDER BY name`)
	} else {
		rows, err = tx.Query(ctx,
			`SELECT `+roleSelectColumns+` FROM roles WHERE tenant_id IS NULL OR tenant_id = $1 ORDER BY tenant_id NULLS FIRST, name`,
			*tenantID)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Role
	for rows.Next() {
		role, err := scanRole(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *role)
	}
	return out, rows.Err()
}

func (r *RoleRepository) FindByID(ctx context.Context, id uuid.UUID) (*domain.Role, error) {
	var out *domain.Role
	err := withPool(ctx, r.pool, func(tx pgx.Tx) error {
		var e error
		out, e = roleFindByIDFromTx(ctx, tx, id)
		return e
	})
	return out, err
}

func roleFindByIDFromTx(ctx context.Context, tx pgx.Tx, id uuid.UUID) (*domain.Role, error) {
	row := tx.QueryRow(ctx, `SELECT `+roleSelectColumns+` FROM roles WHERE id = $1`, id)
	r, err := scanRole(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, domain.NewError(domain.ErrRoleNotFound, "role not found")
		}
		return nil, err
	}
	return r, nil
}

func (r *RoleRepository) ExistsPlatformDefault(ctx context.Context, name string) (bool, error) {
	var exists bool
	err := withPool(ctx, r.pool, func(tx pgx.Tx) error {
		row := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM roles WHERE name = $1 AND tenant_id IS NULL)`, name)
		return row.Scan(&exists)
	})
	return exists, err
}

func (r *RoleRepository) Insert(ctx context.Context, role *domain.Role) (*domain.Role, error) {
	if role.ID == uuid.Nil {
		role.ID = uuid.New()
	}
	var out *domain.Role
	err := withPool(ctx, r.pool, func(tx pgx.Tx) error {
		row := tx.QueryRow(ctx, `
			INSERT INTO roles (id, name, display_name, tenant_id, requires_mfa, is_active, is_assignable)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
			RETURNING `+roleSelectColumns,
			role.ID, role.Name, role.DisplayName, role.TenantID, role.RequiresMFA, role.IsActive, role.IsAssignable)
		created, scanErr := scanRole(row)
		if scanErr != nil {
			if pgcommon.IsUniqueViolation(scanErr) {
				return domain.NewError(domain.ErrConflict, "role name already exists for this tenant").
					WithDetails(map[string]any{"code": "duplicate_name"})
			}
			return scanErr
		}
		entry := domain.RoleCreatedAudit(created, port.AuditRequestFromContext(ctx))
		// roles has no record_version column (last-write-wins, no optimistic
		// locking). The AuditKey uses 1 as a fixed version; updated_at provides
		// the microsecond uniqueness the key needs to survive a DB restore.
		if err := enqueueAudit(ctx, tx, r.audit, domain.AuditKey("roles", created.ID.String(), 1, created.UpdatedAt), entry); err != nil {
			return err
		}
		out = created
		catmetrics.IncWrite("roles", "insert")
		return nil
	})
	return out, err
}

// Update applies patch to the role and returns (updated, wasRetired, err).
// wasRetired is derived from the row-locked pre-image inside the same
// transaction, making it authoritative for the SNS notification type — the
// service must use it instead of its own pre-lock snapshot to prevent the
// SNS event type diverging from the audit entry under concurrent updates.
func (r *RoleRepository) Update(ctx context.Context, id uuid.UUID, patch *domain.RolePatch) (*domain.Role, bool, error) {
	var out *domain.Role
	var wasRetired bool
	err := withPool(ctx, r.pool, func(tx pgx.Tx) error {
		before, lockErr := roleLockByIDFromTx(ctx, tx, id)
		if lockErr != nil {
			return lockErr
		}

		args := []any{id}
		setParts := ""
		if patch.DisplayName != nil {
			args = append(args, *patch.DisplayName)
			setParts += fmt.Sprintf("display_name = $%d, ", len(args))
		}
		if patch.RequiresMFA != nil {
			args = append(args, *patch.RequiresMFA)
			setParts += fmt.Sprintf("requires_mfa = $%d, ", len(args))
		}
		if patch.IsActive != nil {
			args = append(args, *patch.IsActive)
			setParts += fmt.Sprintf("is_active = $%d, ", len(args))
		}
		if setParts == "" {
			out = before
			return nil
		}
		setParts = setParts[:len(setParts)-2] // trim trailing ", "

		sql := "UPDATE roles SET " + setParts + " WHERE id = $1 RETURNING " + roleSelectColumns
		row := tx.QueryRow(ctx, sql, args...)
		updated, scanErr := scanRole(row)
		if scanErr != nil {
			if errors.Is(scanErr, pgx.ErrNoRows) {
				return domain.NewError(domain.ErrRoleNotFound, "role not found")
			}
			return scanErr
		}

		// isRetire is based on the locked before row, not on the stale service-
		// layer snapshot from FindByID — this is the authoritative determination.
		isRetire := patch.IsActive != nil && !*patch.IsActive && before.IsActive
		wasRetired = isRetire
		var entry *domain.AuditEntry
		if isRetire {
			entry = domain.RoleRetiredAudit(updated, port.AuditRequestFromContext(ctx))
		} else {
			entry = domain.RoleUpdatedAudit(before, updated, port.AuditRequestFromContext(ctx))
		}
		// Same version-1 convention as Insert: roles has no record_version.
		// The FOR UPDATE row lock serializes updates to the same role, so two
		// transactions sharing the same Postgres now() tick (same updated_at)
		// for the same role id cannot occur in practice — the second transaction
		// starts after the first releases its lock, advancing the clock.
		if enqErr := enqueueAudit(ctx, tx, r.audit, domain.AuditKey("roles", updated.ID.String(), 1, updated.UpdatedAt), entry); enqErr != nil {
			return enqErr
		}
		out = updated
		catmetrics.IncWrite("roles", "update")
		return nil
	})
	return out, wasRetired, err
}

func roleLockByIDFromTx(ctx context.Context, tx pgx.Tx, id uuid.UUID) (*domain.Role, error) {
	row := tx.QueryRow(ctx, `SELECT `+roleSelectColumns+` FROM roles WHERE id = $1 FOR UPDATE`, id)
	r, err := scanRole(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, domain.NewError(domain.ErrRoleNotFound, "role not found")
		}
		return nil, err
	}
	return r, nil
}
