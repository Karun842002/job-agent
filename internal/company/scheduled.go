package company

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"karun.tech/jobagent/internal/policy"
)

// SeedInspector resolves policy and inspects a registered seed.
type SeedInspector interface {
	Discover(context.Context, int64) ([]Candidate, error)
}

// DiscoverScheduled processes a bounded, fair page of seeds. A session lock
// prevents overlapping cron invocations; the cursor survives process crashes.
func DiscoverScheduled(ctx context.Context, db *sql.DB, inspector SeedInspector, limit int) error {
	if db == nil || inspector == nil || limit <= 0 || limit > 1000 {
		return errors.New("invalid discovery configuration")
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	var acquired bool
	if err = conn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock(1948737203)`).Scan(&acquired); err != nil {
		return err
	}
	if !acquired {
		return errors.New("scheduled discovery already running")
	}
	defer func() {
		unlockCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := conn.ExecContext(unlockCtx, `SELECT pg_advisory_unlock(1948737203)`); err != nil {
			_ = conn.Raw(func(any) error { return driver.ErrBadConn })
		}
	}()
	var cursor int64
	if err = conn.QueryRowContext(ctx, `SELECT last_seed_id FROM discovery_schedule_cursor WHERE singleton`).Scan(&cursor); err != nil {
		return err
	}
	rows, err := conn.QueryContext(ctx, `SELECT id FROM company_seeds ORDER BY CASE WHEN id>$1 THEN 0 ELSE 1 END,id LIMIT $2`, cursor, limit)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	failures := 0
	for _, id := range ids {
		if err = ctx.Err(); err != nil {
			return err
		}
		_, inspectErr := inspector.Discover(ctx, id)
		if inspectErr != nil && !errors.Is(inspectErr, policy.ErrIntakeDenied) && !errors.Is(inspectErr, policy.ErrCapabilityDenied) && !errors.Is(inspectErr, policy.ErrSourceUnregistered) && !errors.Is(inspectErr, sql.ErrNoRows) {
			failures++
			slog.Error("scheduled discovery seed failed", "seed_id", id)
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		if _, err = conn.ExecContext(ctx, `UPDATE discovery_schedule_cursor SET last_seed_id=$1 WHERE singleton`, id); err != nil {
			return err
		}
	}
	if failures > 0 {
		return fmt.Errorf("%d discovery seed(s) failed; inspect redacted service records", failures)
	}
	return nil
}
