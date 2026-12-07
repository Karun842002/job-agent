package boardpoll

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// acquireProviderSlot atomically grants an immediately usable slot or returns
// the next eligible time without reserving a future request.
func acquireProviderSlot(ctx context.Context, db *sql.DB, provider string, spacing time.Duration) (bool, time.Time, error) {
	if db == nil || (provider != "greenhouse" && provider != "ashby") || spacing <= 0 {
		return false, time.Time{}, errors.New("valid provider and positive spacing required")
	}
	var next time.Time
	err := db.QueryRowContext(ctx, `INSERT INTO provider_rate_budget(provider,next_allowed_at) VALUES($1,clock_timestamp()+($2 * interval '1 second'))
 ON CONFLICT(provider) DO UPDATE SET next_allowed_at=clock_timestamp()+($2 * interval '1 second')
 WHERE provider_rate_budget.next_allowed_at <= clock_timestamp() RETURNING next_allowed_at`, provider, spacing.Seconds()).Scan(&next)
	if err == nil {
		return true, next, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return false, time.Time{}, fmt.Errorf("acquire provider slot: %w", err)
	}
	err = db.QueryRowContext(ctx, `SELECT next_allowed_at FROM provider_rate_budget WHERE provider=$1`, provider).Scan(&next)
	return false, next, err
}

func deferProvider(ctx context.Context, db *sql.DB, provider string, until time.Time) error {
	_, err := db.ExecContext(ctx, `INSERT INTO provider_rate_budget(provider,next_allowed_at) VALUES($1,$2) ON CONFLICT(provider) DO UPDATE SET next_allowed_at=GREATEST(provider_rate_budget.next_allowed_at,EXCLUDED.next_allowed_at)`, provider, until)
	return err
}

// BudgetedSource coordinates live request spacing and provider rate limits.
type BudgetedSource struct {
	DB      *sql.DB
	Source  Source
	Spacing time.Duration
}

func (s BudgetedSource) Fetch(ctx context.Context, provider, key string) (Snapshot, error) {
	if s.Source == nil {
		return Snapshot{}, errors.New("source is required")
	}
	for {
		granted, next, err := acquireProviderSlot(ctx, s.DB, provider, s.Spacing)
		if err != nil {
			return Snapshot{}, err
		}
		if granted {
			break
		}
		delay := time.Until(next)
		if delay < 0 {
			delay = 0
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return Snapshot{}, ctx.Err()
		case <-timer.C:
		}
	}
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	snapshot, err := s.Source.Fetch(ctx, provider, key)
	var providerErr *ProviderError
	if errors.As(err, &providerErr) && providerErr.Status == 429 && !providerErr.RetryAfter.IsZero() {
		if updateErr := deferProvider(ctx, s.DB, provider, providerErr.RetryAfter); updateErr != nil {
			return Snapshot{}, errors.Join(err, updateErr)
		}
	}
	return snapshot, err
}
