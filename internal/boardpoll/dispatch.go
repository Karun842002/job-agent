package boardpoll

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"time"
)

// Dispatch claims and processes at most limit due boards with bounded workers.
// Each process callback is responsible for policy checks and lease completion.
func Dispatch(ctx context.Context, db *sql.DB, workers, limit int, leaseDuration time.Duration, process func(context.Context, Lease) error) error {
	if db == nil || workers <= 0 || limit <= 0 || leaseDuration <= 0 || process == nil {
		return errors.New("invalid dispatch configuration")
	}
	if workers > limit {
		workers = limit
	}
	jobs := make(chan struct{}, limit)
	for i := 0; i < limit; i++ {
		jobs <- struct{}{}
	}
	close(jobs)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var failures []error
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range jobs {
				if ctx.Err() != nil {
					return
				}
				lease, err := ClaimDue(ctx, db, leaseDuration)
				if errors.Is(err, sql.ErrNoRows) {
					return
				}
				if err == nil {
					err = process(ctx, lease)
				}
				if err != nil {
					mu.Lock()
					failures = append(failures, err)
					mu.Unlock()
				}
			}
		}()
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		failures = append(failures, err)
	}
	return errors.Join(failures...)
}
