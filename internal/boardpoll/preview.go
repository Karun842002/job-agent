package boardpoll

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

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
