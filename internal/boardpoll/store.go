package boardpoll

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"time"
)

// Lease identifies exclusive, time-limited ownership of one due board.
type Lease struct {
	BoardID             int64
	Provider            string
	BoardKey            string
	Token               string
	ExpiresAt           time.Time
	ConsecutiveFailures int
}

// ClaimDue atomically assigns a due board to one caller.
func ClaimDue(ctx context.Context, db *sql.DB, duration time.Duration) (Lease, error) {
	if duration <= 0 {
		return Lease{}, errors.New("lease duration must be positive")
	}
	var entropy [16]byte
	if _, err := rand.Read(entropy[:]); err != nil {
		return Lease{}, err
	}
	token := hex.EncodeToString(entropy[:])
	var lease Lease
	err := db.QueryRowContext(ctx, `WITH due AS (
 SELECT s.board_id FROM board_poll_schedule s JOIN ats_boards b ON b.id=s.board_id
 WHERE s.next_due_at <= now() AND s.dead_lettered_at IS NULL
 AND (s.lease_expires_at IS NULL OR s.lease_expires_at <= now())
 AND b.state IN ('verified','degraded') AND b.provider IN ('greenhouse','ashby')
 ORDER BY s.next_due_at, s.board_id FOR UPDATE OF s SKIP LOCKED LIMIT 1
 ), claimed AS (
 UPDATE board_poll_schedule s SET lease_token=$1,
 lease_expires_at=now()+($2 * interval '1 second')
 FROM due WHERE s.board_id=due.board_id
 RETURNING s.board_id,s.lease_token,s.lease_expires_at,s.consecutive_failures
 ) SELECT c.board_id,b.provider,b.board_key,c.lease_token,c.lease_expires_at,c.consecutive_failures
 FROM claimed c JOIN ats_boards b ON b.id=c.board_id`, token, duration.Seconds()).Scan(&lease.BoardID, &lease.Provider, &lease.BoardKey, &lease.Token, &lease.ExpiresAt, &lease.ConsecutiveFailures)
	if err != nil {
		return Lease{}, fmt.Errorf("claim due board: %w", err)
	}
	return lease, nil
}

// ErrLeaseLost indicates that the board has been reclaimed or the lease expired.
var ErrLeaseLost = errors.New("board poll lease lost")

// Release schedules a subsequent attempt only while the caller still owns a
// valid lease. A stale worker must never change a newer worker's schedule.
func Release(ctx context.Context, db *sql.DB, lease Lease, nextDue time.Time) error {
	if lease.BoardID <= 0 || lease.Token == "" || nextDue.IsZero() {
		return errors.New("lease and next due time are required")
	}
	result, err := db.ExecContext(ctx, `UPDATE board_poll_schedule
 SET lease_token=NULL, lease_expires_at=NULL, next_due_at=$3
 WHERE board_id=$1 AND lease_token=$2 AND lease_expires_at > now()`, lease.BoardID, lease.Token, nextDue)
	if err != nil {
		return fmt.Errorf("release board lease: %w", err)
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return ErrLeaseLost
	}
	return nil
}

// Completion describes a successful live-mode poll ready for durable storage.
type Completion struct {
	Lease       Lease
	Snapshot    Snapshot
	StartedAt   time.Time
	FinishedAt  time.Time
	NextDue     time.Time
	TraceID     string
	CompanyTier string
}

// Complete atomically stores a successful snapshot and releases its lease.
// authorize must recheck the latest applicable policy inside the transaction.
func Complete(ctx context.Context, db *sql.DB, c Completion, authorize func(context.Context, *sql.Tx) error) error {
	if authorize == nil || c.Lease.BoardID <= 0 || c.Lease.Token == "" || c.TraceID == "" || c.CompanyTier == "" || c.StartedAt.IsZero() || c.FinishedAt.Before(c.StartedAt) || c.NextDue.IsZero() {
		return errors.New("complete poll requires lease, timestamps, trace, tier and authorization")
	}
	if c.Snapshot.Provider != c.Lease.Provider || c.Snapshot.BoardKey != c.Lease.BoardKey {
		return errors.New("snapshot does not match lease")
	}
	if c.Snapshot.Mode != "live" && c.Snapshot.Mode != "mock" && c.Snapshot.Mode != "cached" {
		return errors.New("invalid snapshot mode")
	}
	if err := validate(c.Snapshot.Provider, c.Snapshot.BoardKey, c.Snapshot.Data); err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var token, provider, boardKey, boardState string
	err = tx.QueryRowContext(ctx, `SELECT s.lease_token,b.provider,b.board_key,b.state FROM board_poll_schedule s JOIN ats_boards b ON b.id=s.board_id WHERE s.board_id=$1 AND s.lease_token=$2 AND s.lease_expires_at > clock_timestamp() FOR UPDATE OF s FOR SHARE OF b`, c.Lease.BoardID, c.Lease.Token).Scan(&token, &provider, &boardKey, &boardState)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrLeaseLost
	}
	if err != nil {
		return err
	}
	if provider != c.Lease.Provider || boardKey != c.Lease.BoardKey || (boardState != "verified" && boardState != "degraded") {
		return errors.New("board identity changed during poll")
	}
	if err := authorize(ctx, tx); err != nil {
		return fmt.Errorf("poll commit authorization: %w", err)
	}
	var runID int64
	err = tx.QueryRowContext(ctx, `INSERT INTO board_poll_runs(board_id,lease_token,started_at,finished_at,source_mode,step_mode,outcome,retry_class,trace_id,company_tier) VALUES($1,$2,$3,$4,$5,'LIVE','success','none',$6,$7) RETURNING id`, c.Lease.BoardID, c.Lease.Token, c.StartedAt, c.FinishedAt, c.Snapshot.Mode, c.TraceID, c.CompanyTier).Scan(&runID)
	if err != nil {
		return fmt.Errorf("store poll run: %w", err)
	}
	digest := sha256.Sum256(c.Snapshot.Data)
	_, err = tx.ExecContext(ctx, `INSERT INTO board_poll_snapshots(run_id,payload,content_sha256,captured_at,is_live_observation) VALUES($1,$2,$3,$4,$5)`, runID, c.Snapshot.Data, hex.EncodeToString(digest[:]), c.FinishedAt, c.Snapshot.Mode == "live")
	if err != nil {
		return fmt.Errorf("store snapshot: %w", err)
	}
	result, err := tx.ExecContext(ctx, `UPDATE board_poll_schedule SET lease_token=NULL,lease_expires_at=NULL,next_due_at=$2,consecutive_failures=0 WHERE board_id=$1 AND lease_token=$3 AND lease_expires_at > clock_timestamp()`, c.Lease.BoardID, c.NextDue, c.Lease.Token)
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

// Failure describes a failed attempt and its next scheduled retry.
type Failure struct {
	Lease           Lease
	StartedAt       time.Time
	FinishedAt      time.Time
	NextDue         time.Time
	SourceMode      string
	StepMode        string
	Outcome         string
	RetryClass      string
	TraceID         string
	CompanyTier     string
	DeadLetter      bool
	ExceptionURL    string
	ExceptionSource string
	ExceptionReason string
}

// RecordFailure atomically records a failure and clears its current lease.
func RecordFailure(ctx context.Context, db *sql.DB, failure Failure) error {
	if failure.Lease.BoardID <= 0 || failure.Lease.Token == "" || failure.StartedAt.IsZero() || failure.FinishedAt.Before(failure.StartedAt) || failure.NextDue.IsZero() || failure.Outcome == "" || failure.RetryClass == "" || failure.TraceID == "" || failure.CompanyTier == "" {
		return errors.New("failure record is incomplete")
	}
	if failure.SourceMode != "mock" && failure.SourceMode != "cached" && failure.SourceMode != "live" {
		return errors.New("invalid source mode")
	}
	if failure.StepMode != "LIVE" && failure.StepMode != "AUDIT" && failure.StepMode != "OFF" {
		return errors.New("invalid step mode")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var token string
	err = tx.QueryRowContext(ctx, `SELECT lease_token FROM board_poll_schedule WHERE board_id=$1 AND lease_token=$2 AND lease_expires_at > now() FOR UPDATE`, failure.Lease.BoardID, failure.Lease.Token).Scan(&token)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrLeaseLost
	}
	if err != nil {
		return err
	}
	if failure.ExceptionURL != "" {
		if err := QueueBrowserException(ctx, tx, failure.Lease.BoardID, failure.ExceptionURL, failure.ExceptionSource, failure.ExceptionReason); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO board_poll_runs(board_id,lease_token,started_at,finished_at,source_mode,step_mode,outcome,retry_class,trace_id,company_tier) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, failure.Lease.BoardID, failure.Lease.Token, failure.StartedAt, failure.FinishedAt, failure.SourceMode, failure.StepMode, failure.Outcome, failure.RetryClass, failure.TraceID, failure.CompanyTier)
	if err != nil {
		return fmt.Errorf("store poll failure: %w", err)
	}
	result, err := tx.ExecContext(ctx, `UPDATE board_poll_schedule SET lease_token=NULL,lease_expires_at=NULL,next_due_at=$2,consecutive_failures=consecutive_failures+CASE WHEN $5='LIVE' THEN 1 ELSE 0 END,dead_lettered_at=CASE WHEN $5='AUDIT' THEN dead_lettered_at WHEN $3 THEN now() ELSE NULL END WHERE board_id=$1 AND lease_token=$4 AND lease_expires_at > clock_timestamp()`, failure.Lease.BoardID, failure.NextDue, failure.DeadLetter, failure.Lease.Token, failure.StepMode)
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

// EnsureSchedules adds verified or degraded supported boards to the durable schedule.
// Existing due times, leases and dead-letter state are preserved.
func EnsureSchedules(ctx context.Context, db *sql.DB) (int64, error) {
	if db == nil {
		return 0, errors.New("database is required")
	}
	result, err := db.ExecContext(ctx, `INSERT INTO board_poll_schedule(board_id)
 SELECT id FROM ats_boards WHERE state IN ('verified','degraded') AND provider IN ('greenhouse','ashby')
 ON CONFLICT(board_id) DO NOTHING`)
	if err != nil {
		return 0, fmt.Errorf("initialize board schedules: %w", err)
	}
	return result.RowsAffected()
}
