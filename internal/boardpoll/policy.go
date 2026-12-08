package boardpoll

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"karun.tech/jobagent/internal/policy"
)

// BoardDecision pins the policy used for a board read.
type BoardDecision struct {
	SnapshotID   int64
	Mode         policy.Mode
	CompanyTier  string
	PollInterval string
	Reason       string
}

// ResolveBoardPolicyTx locks the policy while resolving eligible assigned roles.
func ResolveBoardPolicyTx(ctx context.Context, tx *sql.Tx, lease Lease) (BoardDecision, error) {
	if tx == nil || lease.BoardID <= 0 {
		return BoardDecision{}, errors.New("board and transaction required")
	}
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(1948737201)`); err != nil {
		return BoardDecision{}, err
	}
	var companyID, version, companyVersion int64
	var provider, key, tier, defaultMode, companyMode, pollInterval string
	var global, companyEnabled bool
	err := tx.QueryRowContext(ctx, `SELECT b.company_id,b.provider,b.board_key,c.company_tier_id,ct.version,ct.enabled,p.version,p.global_enabled,COALESCE(d.mode,'OFF'),COALESCE(cm.mode,d.mode,'OFF'), COALESCE(ct.settings->>'poll_interval','')
 FROM ats_boards b JOIN companies c ON c.id=b.company_id
 JOIN policy_tiers ct ON ct.axis='company' AND ct.id=c.company_tier_id
 JOIN policy_versions p ON p.version=(SELECT max(version) FROM policy_versions)
 LEFT JOIN step_defaults d ON d.policy_version=p.version AND d.step_key='poll_jobs'
 LEFT JOIN tier_step_modes cm ON cm.policy_version=p.version AND cm.axis='company' AND cm.tier_id=ct.id AND cm.step_key='poll_jobs'
 WHERE b.id=$1 FOR SHARE OF b,c,ct,p`, lease.BoardID).Scan(&companyID, &provider, &key, &tier, &companyVersion, &companyEnabled, &version, &global, &defaultMode, &companyMode, &pollInterval)
	if err != nil {
		return BoardDecision{}, err
	}
	if provider != lease.Provider || key != lease.BoardKey {
		return BoardDecision{}, errors.New("board identity changed")
	}
	host := "boards-api.greenhouse.io"
	if provider == "ashby" {
		host = "api.ashbyhq.com"
	} else if provider != "greenhouse" {
		return BoardDecision{}, errors.New("unsupported provider")
	}
	for _, source := range []string{host, "board:" + provider + ":" + key} {
		if err := policy.CheckSourceTx(ctx, tx, source, policy.Poll); err != nil {
			if errors.Is(err, policy.ErrCapabilityDenied) || errors.Is(err, policy.ErrSourceUnregistered) {
				return BoardDecision{Mode: policy.Off, CompanyTier: tier, PollInterval: pollInterval, Reason: "source_denied"}, nil
			}
			return BoardDecision{}, err
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT rt.id,rt.version,rt.enabled,COALESCE(rm.mode,d.mode,'OFF') FROM role_families f JOIN policy_tiers rt ON rt.axis='role' AND rt.id=f.role_tier_id LEFT JOIN step_defaults d ON d.policy_version=$1 AND d.step_key='poll_jobs' LEFT JOIN tier_step_modes rm ON rm.policy_version=$1 AND rm.axis='role' AND rm.tier_id=rt.id AND rm.step_key='poll_jobs' WHERE rt.id NOT IN ('UNASSIGNED','EXCLUDED') ORDER BY rt.id`, version)
	if err != nil {
		return BoardDecision{}, err
	}
	defer rows.Close()
	var selected *policy.StepInput
	for rows.Next() {
		var roleID, roleMode string
		var roleVersion int64
		var roleEnabled bool
		if err := rows.Scan(&roleID, &roleVersion, &roleEnabled, &roleMode); err != nil {
			return BoardDecision{}, err
		}
		input := policy.StepInput{StepKey: "poll_jobs", PolicyVersion: version, GlobalEnabled: global, SourceAllowed: true, Company: policy.Axis{TierID: tier, Version: companyVersion, Enabled: companyEnabled, Mode: policy.Mode(companyMode)}, Role: policy.Axis{TierID: roleID, Version: roleVersion, Enabled: roleEnabled, Mode: policy.Mode(roleMode)}, Default: policy.Mode(defaultMode)}
		decision, err := policy.ResolveStep(input)
		if err != nil {
			return BoardDecision{}, err
		}
		if decision.Mode == policy.Live {
			copy := input
			selected = &copy
			break
		}
		if decision.Mode == policy.Audit && selected == nil {
			copy := input
			selected = &copy
		}
	}
	if err := rows.Err(); err != nil {
		return BoardDecision{}, err
	}
	if err := rows.Close(); err != nil {
		return BoardDecision{}, err
	}
	if selected == nil {
		return BoardDecision{Mode: policy.Off, CompanyTier: tier, PollInterval: pollInterval, Reason: "tier_or_mode_off"}, nil
	}
	id, decision, err := policy.RecordStep(ctx, tx, *selected)
	if err != nil {
		return BoardDecision{}, fmt.Errorf("record board policy: %w", err)
	}
	return BoardDecision{SnapshotID: id, Mode: decision.Mode, CompanyTier: tier, PollInterval: pollInterval}, nil
}
