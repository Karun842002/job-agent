package tiers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
	"karun.tech/jobagent/internal/audit"
	"karun.tech/jobagent/internal/policy"
)

// ProposeObservedTitle evaluates the observation before creating an unassigned
// provisional family. Identical title variants share one family and prompt.
func (s Store) ProposeObservedTitle(ctx context.Context, in ProposalInput, observed Observation) (int64, bool, error) {
	host, err := validateProposalInput(in)
	if err != nil {
		return 0, false, err
	}
	if in.RoleFamilyID != nil || strings.TrimSpace(observed.Title) == "" {
		return 0, false, ErrInvalid
	}
	for attempt := 0; attempt < 10; attempt++ {
		id, created, err := s.proposeObservedTitleOnce(ctx, in, observed, host)
		var pgerr *pgconn.PgError
		if err == nil || !errors.As(err, &pgerr) || (pgerr.Code != "40001" && !(pgerr.Code == "23505" && pgerr.ConstraintName == "role_families_provisional_title_key")) {
			return id, created, err
		}
	}
	return 0, false, errors.New("role proposal could not be serialized after ten attempts")
}

func (s Store) proposeObservedTitleOnce(ctx context.Context, in ProposalInput, observed Observation, host string) (int64, bool, error) {
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback()
	if err := checkBoardIntakeTx(ctx, tx, in, host); err != nil {
		return 0, false, err
	}
	facts, err := loadKnowledge(ctx, tx)
	if err != nil {
		return 0, false, err
	}
	reliability, err := loadSourceReliability(ctx, tx, host)
	if err != nil {
		return 0, false, err
	}
	in.evidence = EvaluateObservation(facts, observed, reliability)
	if !Relevant(in.evidence) {
		return 0, false, tx.Commit()
	}
	if err := policy.CheckSourceTx(ctx, tx, host, policy.Discovery); err != nil {
		return 0, false, err
	}
	snapshot, decision, _, err := policy.ResolveIntakeTx(ctx, tx, in.CompanyID, "tier_proposal", true)
	if err != nil {
		return 0, false, err
	}
	if decision.Mode == policy.Off {
		return 0, false, policy.ErrIntakeDenied
	}
	title := strings.Join(strings.Fields(observed.Title), " ")
	rows, err := tx.QueryContext(ctx, `SELECT id,role_tier_id FROM role_families WHERE lower(regexp_replace(btrim(name),'[[:space:]]+',' ','g'))=lower(regexp_replace(btrim($1),'[[:space:]]+',' ','g')) ORDER BY id LIMIT 2 FOR SHARE`, title)
	if err != nil {
		return 0, false, err
	}
	var id int64
	var tier string
	count := 0
	for rows.Next() {
		if err := rows.Scan(&id, &tier); err != nil {
			rows.Close()
			return 0, false, err
		}
		count++
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, false, err
	}
	rows.Close()
	if count > 1 {
		return 0, false, errors.New("ambiguous existing role family title")
	}
	if count == 1 && tier != "UNASSIGNED" {
		return 0, false, tx.Commit()
	}
	if decision.Mode == policy.Audit {
		diff, err := json.Marshal(map[string]any{"company_id": in.CompanyID, "would_create_role_proposal": true})
		if err != nil {
			return 0, false, err
		}
		id, err := audit.SavePreviewTx(ctx, tx, audit.Preview{PolicySnapshotID: snapshot, StepRunID: fmt.Sprintf("proposal:%d", in.CompanyID), Diff: diff})
		if err != nil {
			return 0, false, err
		}
		return id, false, tx.Commit()
	}
	if count == 0 {
		if err := tx.QueryRowContext(ctx, `INSERT INTO role_families(name,provisional) VALUES($1,true) RETURNING id`, title).Scan(&id); err != nil {
			return 0, false, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO tier_assignments(axis,target_id,tier_id,tier_version,actor,reason) SELECT 'role',$1,id,version,'system','initial_default' FROM policy_tiers WHERE axis='role' AND id='UNASSIGNED'`, id); err != nil {
			return 0, false, err
		}
		if err := record(ctx, tx, "role_family_created", nil); err != nil {
			return 0, false, err
		}
	}
	in.RoleFamilyID = &id
	proposal, created, err := proposeTx(ctx, tx, in, host)
	if err != nil {
		return 0, false, err
	}
	if err := tx.Commit(); err != nil {
		return 0, false, err
	}
	return proposal, created, nil
}
