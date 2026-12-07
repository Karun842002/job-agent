package boardpoll

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"karun.tech/jobagent/internal/audit"
	"karun.tech/jobagent/internal/policy"
)

// ProcessConfig contains the explicit runtime settings for one board.
type ProcessConfig struct {
	SourceMode, CacheDir, MockURL, TraceID string
	Interval, ProviderSpacing              time.Duration
	Retry                                  RetryPolicy
}

func resolveBoard(ctx context.Context, db *sql.DB, lease Lease) (BoardDecision, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return BoardDecision{}, err
	}
	defer tx.Rollback()
	result, err := ResolveBoardPolicyTx(ctx, tx, lease)
	if err != nil {
		return BoardDecision{}, err
	}
	if err = tx.Commit(); err != nil {
		return BoardDecision{}, err
	}
	return result, nil
}

// ProcessBoard applies the current board policy before a read and at commit.
func ProcessBoard(ctx context.Context, db *sql.DB, lease Lease, config ProcessConfig) error {
	if config.Interval <= 0 || config.TraceID == "" {
		return errors.New("poll interval and trace are required")
	}
	decision, err := resolveBoard(ctx, db, lease)
	if err != nil {
		return err
	}
	if decision.PollInterval != "" {
		interval, err := time.ParseDuration(decision.PollInterval)
		if err != nil || interval <= 0 {
			return errors.New("invalid company tier poll_interval")
		}
		config.Interval = interval
	}
	if decision.Mode == policy.Off {
		return skipBoard(ctx, db, lease, config, decision)
	}
	check := func(ctx context.Context, tx *sql.Tx) error {
		current, err := ResolveBoardPolicyTx(ctx, tx, lease)
		if err != nil {
			return err
		}
		if current.Mode == policy.Off || decision.Mode == policy.Live && current.Mode != policy.Live {
			return policy.ErrPolicyChanged
		}
		return nil
	}
	readCheck := func(ctx context.Context) error {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err = check(ctx, tx); err != nil {
			return err
		}
		return tx.Commit()
	}
	source, err := NewSource(SourceConfig{Mode: config.SourceMode, CacheDir: config.CacheDir, MockURL: config.MockURL, AuthorizeLive: func(ctx context.Context, host string) error { return readCheck(ctx) }})
	if err != nil {
		return err
	}
	if config.SourceMode == "live" {
		if config.ProviderSpacing <= 0 {
			return errors.New("provider spacing required")
		}
		source = BudgetedSource{DB: db, Source: source, Spacing: config.ProviderSpacing}
	}
	config.Retry.SourceMode = config.SourceMode
	if decision.Mode == policy.Live {
		return RunLive(ctx, db, lease, source, config.TraceID, decision.CompanyTier, config.Interval, config.Retry, readCheck, check)
	}
	if err = readCheck(ctx); err != nil {
		return err
	}
	ctx, cancel := context.WithDeadline(ctx, lease.ExpiresAt)
	defer cancel()
	started := time.Now().UTC()
	snapshot, err := source.Fetch(ctx, lease.Provider, lease.BoardKey)
	if err != nil {
		return recordFetchFailure(ctx, db, lease, started, config.TraceID, decision.CompanyTier, config.Retry, "AUDIT", err)
	}
	digest := sha256.Sum256(snapshot.Data)
	var previous sql.NullString
	err = db.QueryRowContext(ctx, `SELECT s.content_sha256 FROM board_poll_snapshots s JOIN board_poll_runs r ON r.id=s.run_id WHERE r.board_id=$1 AND s.is_live_observation ORDER BY r.finished_at DESC LIMIT 1`, lease.BoardID).Scan(&previous)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	diff, err := json.Marshal(map[string]any{"board_id": lease.BoardID, "source_mode": snapshot.Mode, "previous_hash": previous.String, "observed_hash": hex.EncodeToString(digest[:]), "changed": !previous.Valid || previous.String != hex.EncodeToString(digest[:])})
	if err != nil {
		return err
	}
	return FinishAudit(ctx, db, lease, audit.Preview{PolicySnapshotID: decision.SnapshotID, StepRunID: config.TraceID, Diff: diff}, snapshot.Mode, config.TraceID, decision.CompanyTier, started, time.Now().Add(config.Interval), check)
}

func skipBoard(ctx context.Context, db *sql.DB, lease Lease, config ProcessConfig, decision BoardDecision) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	current, err := ResolveBoardPolicyTx(ctx, tx, lease)
	if err != nil {
		return err
	}
	if current.Mode != policy.Off {
		return policy.ErrPolicyChanged
	}
	now := time.Now().UTC()
	result, err := tx.ExecContext(ctx, `UPDATE board_poll_schedule SET lease_token=NULL,lease_expires_at=NULL,next_due_at=$3 WHERE board_id=$1 AND lease_token=$2 AND lease_expires_at>clock_timestamp()`, lease.BoardID, lease.Token, now.Add(config.Interval))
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
	_, err = tx.ExecContext(ctx, `INSERT INTO board_poll_runs(board_id,lease_token,started_at,finished_at,source_mode,step_mode,outcome,retry_class,trace_id,company_tier) VALUES($1,$2,$3,$3,$4,'OFF','skipped',$7,$5,$6)`, lease.BoardID, lease.Token, now, config.SourceMode, config.TraceID, decision.CompanyTier, current.Reason)
	if err != nil {
		return fmt.Errorf("record skipped board: %w", err)
	}
	return tx.Commit()
}
