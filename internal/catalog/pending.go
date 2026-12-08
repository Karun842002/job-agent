package catalog

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"karun.tech/jobagent/internal/boardpoll"
	"karun.tech/jobagent/internal/policy"
)

// IngestPending processes a bounded page of snapshots that need ingestion.
// Errors for individual snapshots do not prevent other boards from progressing.
func IngestPending(ctx context.Context, db *sql.DB, grace time.Duration, limit int) error {
	if db == nil || grace <= 0 || limit <= 0 || limit > 1000 {
		return errors.New("invalid pending snapshot configuration")
	}
	rows, err := db.QueryContext(ctx, `SELECT r.id,b.id,b.provider,b.board_key FROM board_poll_snapshots s JOIN board_poll_runs r ON r.id=s.run_id JOIN ats_boards b ON b.id=r.board_id LEFT JOIN catalog_ingested_snapshots i ON i.run_id=s.run_id LEFT JOIN catalog_pending_attempts a ON a.run_id=s.run_id WHERE i.run_id IS NULL AND r.outcome='success' AND r.step_mode='LIVE' ORDER BY a.attempted_at ASC NULLS FIRST,s.captured_at,r.id LIMIT $1`, limit)
	if err != nil {
		return err
	}
	type item struct {
		runID int64
		lease boardpoll.Lease
	}
	var items []item
	for rows.Next() {
		var entry item
		if err = rows.Scan(&entry.runID, &entry.lease.BoardID, &entry.lease.Provider, &entry.lease.BoardKey); err != nil {
			rows.Close()
			return err
		}
		items = append(items, entry)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	var failures []error
	for _, entry := range items {
		err = Ingest(ctx, db, entry.runID, grace, BoardPolicy(entry.lease), JobPolicy(entry.lease.BoardID))
		if err == nil {
			continue
		}
		if !errors.Is(err, ErrPendingPolicy) {
			if _, updateErr := db.ExecContext(ctx, `INSERT INTO catalog_pending_attempts(run_id,attempted_at) VALUES($1,now()) ON CONFLICT(run_id) DO UPDATE SET attempted_at=EXCLUDED.attempted_at`, entry.runID); updateErr != nil {
				failures = append(failures, updateErr)
			}
		}
		if !errors.Is(err, policy.ErrPolicyChanged) && !errors.Is(err, ErrPendingPolicy) {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}
