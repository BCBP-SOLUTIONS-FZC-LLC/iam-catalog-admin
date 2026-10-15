package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/domain"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/iam-catalog-admin/internal/core/port"
	"github.com/BCBP-SOLUTIONS-FZC-LLC/platform-pgcommon/v2/pkg/pgcommon"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// maxAuditErrorLen caps last_error so an arbitrarily long upstream error
// body never bloats the row.
const maxAuditErrorLen = 1024

// defaultClaimLease is how long a claimed row stays invisible to other
// replicas' claims. It must outlast the whole batch's delivery, since rows
// are delivered one after another; see WithClaimLease.
const defaultClaimLease = 5 * time.Minute

// enqueueAuditFromTx writes entry to pending_audit_entries under id inside
// tx, the same transaction as the departments/plans write it records
// (LLD §7.6.1). A nil entry (nothing changed) writes nothing. ON CONFLICT
// makes re-enqueuing the same change (same id) a no-op.
func enqueueAuditFromTx(ctx context.Context, tx pgx.Tx, id uuid.UUID, entry *domain.AuditEntry) error {
	if entry == nil {
		return nil
	}
	body, err := json.Marshal(entry)
	if err != nil {
		return fmt.Errorf("pending_audit_entries: encode entry: %w", err)
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO pending_audit_entries (id, entry) VALUES ($1, $2)
		ON CONFLICT (id) DO NOTHING`, id, body)
	return err
}

// PendingAuditEntryRepository implements port.PendingAuditEntryRepository,
// the drain side of pending_audit_entries.
type PendingAuditEntryRepository struct {
	pool  *pgcommon.Pool
	lease time.Duration
}

var _ port.PendingAuditEntryRepository = (*PendingAuditEntryRepository)(nil)

func NewPendingAuditEntryRepository(pool *pgcommon.Pool) *PendingAuditEntryRepository {
	return &PendingAuditEntryRepository{pool: pool, lease: defaultClaimLease}
}

// WithClaimLease sets the claim lease (default 5 min). The composition root
// passes batch size × per-request timeout plus headroom, so a row near the
// end of a slow batch is not re-claimed, and re-sent, by another replica
// while it is still waiting its turn. Ignored if d <= 0.
func (r *PendingAuditEntryRepository) WithClaimLease(d time.Duration) *PendingAuditEntryRepository {
	if d > 0 {
		r.lease = d
	}
	return r
}

// ClaimDue claims up to limit due pending rows, oldest-due first. The
// single UPDATE ... FOR UPDATE SKIP LOCKED statement increments attempts
// and leases each row (next_attempt_at = now() + lease) atomically, so a
// concurrent replica's claim skips rows in flight, and a row whose delivery
// crashes mid-flight is retried once its lease lapses. The retry backoff
// itself is set by MarkRetry, once the attempt has actually failed.
func (r *PendingAuditEntryRepository) ClaimDue(ctx context.Context, limit int) ([]*domain.PendingAuditEntry, error) {
	var out []*domain.PendingAuditEntry
	err := withPool(ctx, r.pool, func(tx pgx.Tx) error {
		var e error
		out, e = claimDueFromTx(ctx, tx, limit, r.lease)
		return e
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// claimDueFromTx is ClaimDue's transaction body, factored out so the
// white-box suite can drive its scan/decode branches with a mock tx.
func claimDueFromTx(ctx context.Context, tx pgx.Tx, limit int, lease time.Duration) ([]*domain.PendingAuditEntry, error) {
	rows, err := tx.Query(ctx, `
		UPDATE pending_audit_entries
		SET attempts = attempts + 1,
		    next_attempt_at = now() + make_interval(secs => $2)
		WHERE id IN (
			SELECT id FROM pending_audit_entries
			WHERE status = 'pending' AND next_attempt_at <= now()
			ORDER BY next_attempt_at
			LIMIT $1
			FOR UPDATE SKIP LOCKED)
		RETURNING id, entry, attempts`, limit, lease.Seconds())
	if err != nil {
		return nil, err
	}
	var out []*domain.PendingAuditEntry
	undecodable := map[uuid.UUID]string{}
	for rows.Next() {
		var p domain.PendingAuditEntry
		var body []byte
		if err := rows.Scan(&p.ID, &body, &p.Attempts); err != nil {
			rows.Close()
			return nil, err
		}
		if err := json.Unmarshal(body, &p.Entry); err != nil {
			undecodable[p.ID] = "decode entry: " + err.Error()
			continue
		}
		out = append(out, &p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// A row that can't be decoded can never be delivered. Park it as
	// 'failed' in this same transaction (so the failed-entries alert fires)
	// rather than failing the whole claim, which would block every other
	// row behind it on every tick.
	for id, reason := range undecodable {
		if _, err := tx.Exec(ctx, `UPDATE pending_audit_entries SET status = 'failed', last_error = $2 WHERE id = $1`, id, truncate(reason, maxAuditErrorLen)); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// MarkDelivered deletes delivered row id.
func (r *PendingAuditEntryRepository) MarkDelivered(ctx context.Context, id uuid.UUID) error {
	return withPool(ctx, r.pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `DELETE FROM pending_audit_entries WHERE id = $1`, id)
		return err
	})
}

// MarkRetry records lastErr on row id and schedules its next attempt after
// min(2^attempts s, 5 min), replacing the claim lease. attempts was already
// incremented by the claim, so the first retry waits 2 s.
func (r *PendingAuditEntryRepository) MarkRetry(ctx context.Context, id uuid.UUID, lastErr string) error {
	return withPool(ctx, r.pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			UPDATE pending_audit_entries
			SET last_error = $2,
			    next_attempt_at = now() + LEAST(power(2, attempts) * interval '1 second', interval '5 minutes')
			WHERE id = $1`, id, truncate(lastErr, maxAuditErrorLen))
		return err
	})
}

// MarkFailed parks row id as permanently 'failed'.
func (r *PendingAuditEntryRepository) MarkFailed(ctx context.Context, id uuid.UUID, lastErr string) error {
	return withPool(ctx, r.pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE pending_audit_entries SET status = 'failed', last_error = $2 WHERE id = $1`, id, truncate(lastErr, maxAuditErrorLen))
		return err
	})
}

// CountByStatus returns the row count per status. Both statuses are always
// present so a drained backlog reports 0 rather than a stale gauge value.
func (r *PendingAuditEntryRepository) CountByStatus(ctx context.Context) (map[string]int, error) {
	var out map[string]int
	err := withPool(ctx, r.pool, func(tx pgx.Tx) error {
		var e error
		out, e = countByStatusFromTx(ctx, tx)
		return e
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// countByStatusFromTx is CountByStatus's transaction body, factored out for
// the white-box suite like claimDueFromTx.
func countByStatusFromTx(ctx context.Context, tx pgx.Tx) (map[string]int, error) {
	rows, err := tx.Query(ctx, `SELECT status, count(*) FROM pending_audit_entries GROUP BY status`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{"pending": 0, "failed": 0}
	for rows.Next() {
		var status string
		var n int
		if err := rows.Scan(&status, &n); err != nil {
			return nil, err
		}
		out[status] = n
	}
	return out, rows.Err()
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
