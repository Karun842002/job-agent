package tiers

import (
	"context"
	"database/sql"
	"errors"
	"net/url"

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
	u, err := url.Parse(in.SourceURL)
	if err != nil {
		return ErrInvalid
	}
	expected := "/v1/boards/" + key + "/jobs"
	if provider == "ashby" {
		expected = "/posting-api/job-board/" + key
	}
	if u.Path != expected {
		return errors.New("board source does not match board identity")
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
