package boardpoll

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

func TestBudgetedSourceCancellationBeforeRequest(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	var exists bool
	if err = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM provider_rate_budget WHERE provider='ashby')`).Scan(&exists); err != nil {
		t.Fatal(err)
	}
	if exists {
		t.Skip("provider budget already in use")
	}
	defer db.ExecContext(ctx, `DELETE FROM provider_rate_budget WHERE provider='ashby'`)
	if _, _, err = acquireProviderSlot(ctx, db, "ashby", time.Minute); err != nil {
		t.Fatal(err)
	}
	deadline, cancel := context.WithTimeout(ctx, 30*time.Millisecond)
	defer cancel()
	source := &countingSource{}
	_, err = (BudgetedSource{DB: db, Source: source, Spacing: time.Minute}).Fetch(deadline, "ashby", "example")
	if !errors.Is(err, context.DeadlineExceeded) || source.calls != 0 {
		t.Fatalf("error=%v calls=%d", err, source.calls)
	}
}

func TestProviderBudgetConcurrentAndRetryAfter(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	var exists bool
	if err = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM provider_rate_budget WHERE provider='greenhouse')`).Scan(&exists); err != nil {
		t.Fatal(err)
	}
	if exists {
		t.Skip("provider budget already in use")
	}
	defer db.ExecContext(ctx, `DELETE FROM provider_rate_budget WHERE provider='greenhouse'`)
	grants := make(chan bool, 3)
	errs := make(chan error, 3)
	var wg sync.WaitGroup
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			granted, _, err := acquireProviderSlot(ctx, db, "greenhouse", time.Second)
			grants <- granted
			errs <- err
		}()
	}
	wg.Wait()
	close(grants)
	close(errs)
	count := 0
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	for granted := range grants {
		if granted {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("granted=%d", count)
	}
	retryAt := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	if err := deferProvider(ctx, db, "greenhouse", retryAt); err != nil {
		t.Fatal(err)
	}
	granted, next, err := acquireProviderSlot(ctx, db, "greenhouse", time.Second)
	if err != nil || granted || next.Before(retryAt) {
		t.Fatalf("grant=%t next=%v retry=%v error=%v", granted, next, retryAt, err)
	}
}

func TestRateLimitDefersFollowingWorker(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	var exists bool
	if err = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM provider_rate_budget WHERE provider='greenhouse')`).Scan(&exists); err != nil {
		t.Fatal(err)
	}
	if exists {
		t.Skip("provider budget already in use")
	}
	defer db.ExecContext(ctx, `DELETE FROM provider_rate_budget WHERE provider='greenhouse'`)
	retryAt := time.Now().Add(time.Minute)
	limited := BudgetedSource{DB: db, Source: errorSource{err: &ProviderError{Status: 429, RetryAfter: retryAt}}, Spacing: time.Millisecond}
	if _, err = limited.Fetch(ctx, "greenhouse", "example"); err == nil {
		t.Fatal("expected provider rate limit")
	}
	waiting, cancel := context.WithTimeout(ctx, 30*time.Millisecond)
	defer cancel()
	source := &countingSource{}
	_, err = (BudgetedSource{DB: db, Source: source, Spacing: time.Millisecond}).Fetch(waiting, "greenhouse", "example")
	if !errors.Is(err, context.DeadlineExceeded) || source.calls != 0 {
		t.Fatalf("error=%v calls=%d", err, source.calls)
	}
}
