package catalog

import (
	"context"
	"database/sql"
	"errors"

	"karun.tech/jobagent/internal/boardpoll"
	"karun.tech/jobagent/internal/policy"
)

// JobPolicy returns a fail-closed policy check for a board's normalized jobs.
func JobPolicy(boardID int64) func(context.Context, *sql.Tx, Job) (bool, error) {
	return func(ctx context.Context, tx *sql.Tx, job Job) (bool, error) {
		if boardID <= 0 {
			return false, errors.New("board is required")
		}
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(1948737201)`); err != nil {
			return false, err
		}
		for _, step := range []string{"poll_jobs", "normalise_jobs"} {
			allowed, err := jobStepPolicy(ctx, tx, boardID, job, step)
			if err != nil || !allowed {
				return false, err
			}
		}
		return true, nil
	}
}

func jobStepPolicy(ctx context.Context, tx *sql.Tx, boardID int64, job Job, step string) (bool, error) {
	var provider, key, companyID, companyMode, roleMode, defaultMode, roleID string
	var version, companyVersion, roleVersion int64
	var global, companyEnabled, roleEnabled bool
	rows, err := tx.QueryContext(ctx, `SELECT b.provider,b.board_key,c.company_tier_id,ct.enabled,ct.version,rt.id,rt.enabled,rt.version,p.version,p.global_enabled,COALESCE(d.mode,'OFF'),COALESCE(cm.mode,d.mode,'OFF'),COALESCE(rm.mode,d.mode,'OFF')
   FROM ats_boards b JOIN companies c ON c.id=b.company_id JOIN policy_tiers ct ON ct.axis='company' AND ct.id=c.company_tier_id
   JOIN role_families f ON lower(regexp_replace(btrim(f.name),'[[:space:]]+',' ','g'))=lower(regexp_replace(btrim($2),'[[:space:]]+',' ','g'))
   JOIN policy_tiers rt ON rt.axis='role' AND rt.id=f.role_tier_id
   JOIN policy_versions p ON p.version=(SELECT max(version) FROM policy_versions)
   LEFT JOIN step_defaults d ON d.policy_version=p.version AND d.step_key=$3
   LEFT JOIN tier_step_modes cm ON cm.policy_version=p.version AND cm.axis='company' AND cm.tier_id=ct.id AND cm.step_key=$3
   LEFT JOIN tier_step_modes rm ON rm.policy_version=p.version AND rm.axis='role' AND rm.tier_id=rt.id AND rm.step_key=$3
   WHERE b.id=$1 LIMIT 2`, boardID, job.Title, step)
	if err != nil {
		return false, err
	}
	count := 0
	for rows.Next() {
		if err = rows.Scan(&provider, &key, &companyID, &companyEnabled, &companyVersion, &roleID, &roleEnabled, &roleVersion, &version, &global, &defaultMode, &companyMode, &roleMode); err != nil {
			rows.Close()
			return false, err
		}
		count++
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return false, err
	}
	rows.Close()
	if count != 1 {
		return false, nil
	}
	host := "boards-api.greenhouse.io"
	if provider == "ashby" {
		host = "api.ashbyhq.com"
	} else if provider != "greenhouse" {
		return false, errors.New("unsupported provider")
	}
	for _, source := range []string{host, "board:" + provider + ":" + key} {
		if err = policy.CheckSourceTx(ctx, tx, source, policy.Poll); err != nil {
			if errors.Is(err, policy.ErrCapabilityDenied) || errors.Is(err, policy.ErrSourceUnregistered) {
				return false, nil
			}
			return false, err
		}
	}
	input := policy.StepInput{StepKey: step, PolicyVersion: version, GlobalEnabled: global, SourceAllowed: true, Default: policy.Mode(defaultMode), Company: policy.Axis{TierID: companyID, Enabled: companyEnabled, Version: companyVersion, Mode: policy.Mode(companyMode)}, Role: policy.Axis{TierID: roleID, Enabled: roleEnabled, Version: roleVersion, Mode: policy.Mode(roleMode)}}
	_, decision, err := policy.RecordStep(ctx, tx, input)
	if err != nil {
		return false, err
	}
	return decision.Mode == policy.Live, nil
}

// BoardPolicy rechecks source and board policy even for an empty snapshot.
func BoardPolicy(lease boardpoll.Lease) func(context.Context, *sql.Tx) error {
	return func(ctx context.Context, tx *sql.Tx) error {
		decision, err := boardpoll.ResolveBoardPolicyTx(ctx, tx, lease)
		if err != nil {
			return err
		}
		if decision.Mode != policy.Live {
			return policy.ErrPolicyChanged
		}
		return nil
	}
}
