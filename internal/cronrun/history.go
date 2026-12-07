// Package cronrun records the lifecycle of scheduled command invocations.
package cronrun

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Run identifies a scheduled command invocation.
type Run struct {
	ID        string
	Job       string
	Host      string
	TraceID   string
	DueAt     time.Time
	StartedAt time.Time
}

// Start durably records a running invocation before launching its process.
func Start(ctx context.Context, db *sql.DB, run Run) error {
	if run.ID == "" || run.Job == "" || run.Host == "" || run.TraceID == "" || run.DueAt.IsZero() || run.StartedAt.IsZero() {
		return errors.New("incomplete cron run")
	}
	_, err := db.ExecContext(ctx, `INSERT INTO cron_runs(run_id,job_name,host,due_at,started_at,outcome,trace_id) VALUES($1,$2,$3,$4,$5,'RUNNING',$6)`, run.ID, run.Job, run.Host, run.DueAt, run.StartedAt, run.TraceID)
	return err
}

// Finish transitions a running invocation to a terminal state exactly once.
func Finish(ctx context.Context, db *sql.DB, id string, finished time.Time, outcome, errorClass string) error {
	if id == "" || finished.IsZero() || (outcome != "SUCCESS" && outcome != "FAILED") {
		return errors.New("invalid cron completion")
	}
	result, err := db.ExecContext(ctx, `UPDATE cron_runs SET finished_at=$2,outcome=$3,error_class=$4 WHERE run_id=$1 AND outcome='RUNNING'`, id, finished, outcome, errorClass)
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows != 1 {
		return errors.New("cron run missing or already finished")
	}
	return nil
}
