package boardpoll

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"karun.tech/jobagent/internal/audit"
)

// SaveAuditPreview persists a shadow diff while the board lease is valid.
// authorize must recheck current policy within the transaction.
func SaveAuditPreview(ctx context.Context, db *sql.DB, lease Lease, preview audit.Preview, authorize func(context.Context, *sql.Tx) error) error {
	if lease.BoardID <= 0 || lease.Token == "" || authorize == nil {
		return errors.New("lease and authorization are required")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var token string
	err = tx.QueryRowContext(ctx, `SELECT lease_token FROM board_poll_schedule WHERE board_id=$1 AND lease_token=$2 AND lease_expires_at > clock_timestamp() FOR UPDATE`, lease.BoardID, lease.Token).Scan(&token)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrLeaseLost
	}
	if err != nil {
		return err
	}
	if err = authorize(ctx, tx); err != nil {
		return fmt.Errorf("audit preview authorization: %w", err)
	}
	if _, err = audit.SavePreviewTx(ctx, tx, preview); err != nil {
		return err
	}
	var valid bool
	if err = tx.QueryRowContext(ctx, `SELECT lease_expires_at > clock_timestamp() FROM board_poll_schedule WHERE board_id=$1 AND lease_token=$2`, lease.BoardID, lease.Token).Scan(&valid); err != nil {
		return err
	}
	if !valid {
		return ErrLeaseLost
	}
	return tx.Commit()
}

// FinishAudit records a preview and audit run without modifying live snapshots.
func FinishAudit(ctx context.Context, db *sql.DB, lease Lease, preview audit.Preview, sourceMode, traceID, companyTier string, started, nextDue time.Time, authorize func(context.Context, *sql.Tx) error) error {
	if db == nil || authorize == nil || lease.BoardID <= 0 || lease.Token == "" || started.IsZero() || nextDue.IsZero() || traceID == "" || companyTier == "" {
		return errors.New("invalid audit completion")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var token string
	if err = tx.QueryRowContext(ctx, `SELECT lease_token FROM board_poll_schedule WHERE board_id=$1 AND lease_token=$2 AND lease_expires_at>clock_timestamp() FOR UPDATE`, lease.BoardID, lease.Token).Scan(&token); errors.Is(err, sql.ErrNoRows) {
		return ErrLeaseLost
	} else if err != nil {
		return err
	}
	if err = authorize(ctx, tx); err != nil {
		return err
	}
	if _, err = audit.SavePreviewTx(ctx, tx, preview); err != nil {
		return err
	}
	now := time.Now().UTC()
	if _, err = tx.ExecContext(ctx, `INSERT INTO board_poll_runs(board_id,lease_token,started_at,finished_at,source_mode,step_mode,outcome,retry_class,trace_id,company_tier) VALUES($1,$2,$3,$4,$5,'AUDIT','preview','none',$6,$7)`, lease.BoardID, lease.Token, started, now, sourceMode, traceID, companyTier); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `UPDATE board_poll_schedule SET lease_token=NULL,lease_expires_at=NULL,next_due_at=$3 WHERE board_id=$1 AND lease_token=$2 AND lease_expires_at>clock_timestamp()`, lease.BoardID, lease.Token, nextDue)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return ErrLeaseLost
	}
	return tx.Commit()
}
