package tiers

import (
	"context"
	"database/sql"
	"errors"

	"karun.tech/jobagent/internal/policy"
)

// checkBoardIntakeTx keeps validation and source permissions in force at the
// proposal transaction boundary, even if configuration changes after a read.
func checkBoardIntakeTx(ctx context.Context, tx *sql.Tx, in ProposalInput, host string) error {
	if in.BoardID == 0 {
		return nil
	}
	if in.BoardID < 0 {
		return ErrInvalid
	}
	if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(1948737201)"); err != nil {
		return err
	}
	var provider, key string
	if err := tx.QueryRowContext(ctx, "SELECT provider,board_key FROM ats_boards WHERE id=$1 AND company_id=$2 FOR SHARE", in.BoardID, in.CompanyID).Scan(&provider, &key); err != nil {
		return err
	}
	if (provider != "greenhouse" || host != "boards-api.greenhouse.io") && (provider != "ashby" || host != "api.ashbyhq.com") {
		return errors.New("board source does not match provider")
	}
	for _, source := range []string{host, "board:" + provider + ":" + key} {
		if err := policy.CheckSourceTx(ctx, tx, source, policy.Discovery); err != nil {
			return err
		}
	}
	_, decision, _, err := policy.ResolveIntakeTx(ctx, tx, in.CompanyID, "validate_board", true)
	if err != nil {
		return err
	}
	if decision.Mode != policy.Live {
		return policy.ErrIntakeDenied
	}
	return nil
}
