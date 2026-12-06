package company

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"time"

	"karun.tech/jobagent/internal/policy"
	"karun.tech/jobagent/internal/tiers"
)

// initialObservations stores only minimal public fields. The board-scoped lock
// makes a successful initial capture reusable across concurrent validations.
func (v *Validator) initialObservations(ctx context.Context, board Board, guard *intakeGuard, host string, initial []byte, proposalMode policy.Mode) ([]tiers.Observation, string, error) {
	path := "/v1/boards/" + board.Key + "/jobs"
	if board.Provider == "ashby" {
		path = "/posting-api/job-board/" + board.Key
	}
	source := (&url.URL{Scheme: "https", Host: host, Path: path}).String()
	tx, err := v.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, "", err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('initial-board:' || ($1::bigint)::text, 0))", board.ID); err != nil {
		return nil, "", err
	}
	var saved []byte
	var skillIndexVersion int
	err = tx.QueryRowContext(ctx, `SELECT observations,skill_index_version FROM initial_board_observations WHERE board_id=$1 AND provider=$2 AND board_key=$3`, board.ID, board.Provider, board.Key).Scan(&saved, &skillIndexVersion)
	if err == nil {
		if skillIndexVersion != 1 {
			return nil, "", errors.New("initial board capture lacks the current skill index; a reviewed recapture is required")
		}
		var jobs []tiers.Observation
		if err := json.Unmarshal(saved, &jobs); err != nil {
			return nil, "", err
		}
		if err := guard.checkCommit(ctx, tx, host); err != nil {
			return nil, "", err
		}
		if err := checkInitialBoardIdentity(ctx, tx, board); err != nil {
			return nil, "", err
		}
		_, decision, _, err := policy.ResolveIntakeTx(ctx, tx, board.CompanyID, "tier_proposal", true)
		if err != nil {
			return nil, "", err
		}
		if decision.Mode != proposalMode {
			return nil, "", policy.ErrPolicyChanged
		}
		return jobs, source, tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, "", err
	}
	data := initial
	if board.Provider == "greenhouse" {
		authorize := func(ctx context.Context, requestHost string) error {
			if requestHost != host {
				return policy.ErrCapabilityDenied
			}
			return guard.authorize(ctx, requestHost)
		}
		fetchCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		// The content flag supplies descriptions for deterministic skills evidence;
		// only public-text fingerprints, never descriptions, are persisted.
		status, body, fetchErr := v.fetch(fetchCtx, source+"?content=true", []string{host}, authorize)
		cancel()
		if fetchErr != nil {
			return nil, "", fetchErr
		}
		if status < 200 || status >= 300 {
			return nil, "", fmt.Errorf("initial board read returned status %d", status)
		}
		data = body
	}
	jobs, err := boardObservations(board.Provider, data)
	if err != nil {
		return nil, "", err
	}
	encoded, err := json.Marshal(jobs)
	if err != nil {
		return nil, "", err
	}
	if err := guard.checkCommit(ctx, tx, host); err != nil {
		return nil, "", err
	}
	if err := checkInitialBoardIdentity(ctx, tx, board); err != nil {
		return nil, "", err
	}
	_, decision, _, err := policy.ResolveIntakeTx(ctx, tx, board.CompanyID, "tier_proposal", true)
	if err != nil {
		return nil, "", err
	}
	if decision.Mode != proposalMode {
		return nil, "", policy.ErrPolicyChanged
	}
	if proposalMode == policy.Audit {
		return jobs, source, tx.Commit()
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO initial_board_observations(board_id,provider,board_key,source_url,observations) VALUES($1,$2,$3,$4,$5)`, board.ID, board.Provider, board.Key, source, encoded); err != nil {
		return nil, "", err
	}
	if err := tx.Commit(); err != nil {
		return nil, "", err
	}
	return jobs, source, nil
}

func checkInitialBoardIdentity(ctx context.Context, tx *sql.Tx, board Board) error {
	var id int64
	err := tx.QueryRowContext(ctx, `SELECT id FROM ats_boards WHERE id=$1 AND company_id=$2 AND provider=$3 AND region=$4 AND board_key=$5 FOR SHARE`, board.ID, board.CompanyID, board.Provider, board.Region, board.Key).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return errors.New("board changed during initial read")
	}
	return err
}

func (v *Validator) proposeInitial(ctx context.Context, board Board, source string, observations []tiers.Observation) error {
	store := tiers.Store{DB: v.DB}
	// Until a shorter review deadline is configured, retain pending prompts.
	expires := time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC)
	in := tiers.ProposalInput{CompanyID: board.CompanyID, BoardID: board.ID, SourceURL: source, ExpiresAt: expires}
	var companyTier string
	if err := v.DB.QueryRowContext(ctx, "SELECT company_tier_id FROM companies WHERE id=$1", board.CompanyID).Scan(&companyTier); err != nil {
		return err
	}
	for _, obs := range observations {
		if companyTier == "UNASSIGNED" {
			if _, _, err := store.ProposeObservation(ctx, in, obs); err != nil {
				return fmt.Errorf("propose company: %w", err)
			}
		}
		if _, _, err := store.ProposeObservedTitle(ctx, in, obs); err != nil {
			return fmt.Errorf("propose role: %w", err)
		}
	}
	return nil
}

// needsInitialRead avoids fetching listings until there is verified candidate
// evidence and an explicit positive reliability assessment for this source.
func (v *Validator) needsInitialRead(ctx context.Context, host string, companyID int64) (bool, policy.Mode, error) {
	_, decision, _, err := policy.ResolveIntake(ctx, v.DB, companyID, "tier_proposal", true)
	if err != nil {
		return false, policy.Off, err
	}
	if decision.Mode == policy.Off {
		return false, policy.Off, nil
	}
	reliability, err := tiers.LoadSourceReliability(ctx, v.DB, host)
	if err != nil {
		return false, policy.Off, err
	}
	if reliability != tiers.Matches {
		return false, policy.Off, nil
	}
	facts, err := tiers.LoadKnowledge(ctx, v.DB)
	if err != nil {
		return false, policy.Off, err
	}
	var experience, location, target bool
	for _, fact := range facts {
		switch fact.Kind {
		case "experience":
			experience = true
		case "preferred_location":
			location = true
		case "target_title", "skill":
			target = true
		}
	}
	return experience && location && target, decision.Mode, nil
}
