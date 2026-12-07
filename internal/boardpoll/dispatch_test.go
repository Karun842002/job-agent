package boardpoll

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"sync/atomic"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

func TestDispatchContinuesAfterBoardError(t *testing.T) {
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
	var companyID int64
	suffix := time.Now().UnixNano()
	if err = db.QueryRowContext(ctx, `INSERT INTO companies(name,domain) VALUES('dispatch fixture',$1) RETURNING id`, fmt.Sprintf("dispatch-%d.invalid", suffix)).Scan(&companyID); err != nil {
		t.Fatal(err)
	}
	defer func() {
		db.ExecContext(ctx, `DELETE FROM board_poll_schedule WHERE board_id IN (SELECT id FROM ats_boards WHERE company_id=$1)`, companyID)
		db.ExecContext(ctx, `DELETE FROM ats_boards WHERE company_id=$1`, companyID)
		db.ExecContext(ctx, `DELETE FROM companies WHERE id=$1`, companyID)
	}()
	for i := 0; i < 3; i++ {
		var id int64
		if err = db.QueryRowContext(ctx, `INSERT INTO ats_boards(company_id,provider,board_key,state) VALUES($1,'greenhouse',$2,'verified') RETURNING id`, companyID, fmt.Sprintf("dispatch%d_%d", suffix, i)).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if _, err = db.ExecContext(ctx, `INSERT INTO board_poll_schedule(board_id) VALUES($1)`, id); err != nil {
			t.Fatal(err)
		}
	}
	var calls atomic.Int32
	err = Dispatch(ctx, db, 2, 3, time.Minute, func(ctx context.Context, lease Lease) error {
		n := calls.Add(1)
		if err := Release(ctx, db, lease, time.Now().Add(time.Hour)); err != nil {
			return err
		}
		if n == 1 {
			return errors.New("fixture failure")
		}
		return nil
	})
	if err == nil || calls.Load() != 3 {
		t.Fatalf("calls=%d error=%v", calls.Load(), err)
	}
}

type dispatchFixtureSource struct{ calls atomic.Int32 }

func (s *dispatchFixtureSource) Fetch(_ context.Context, provider, key string) (Snapshot, error) {
	if s.calls.Add(1) == 1 {
		return Snapshot{}, &ProviderError{Status: 429, RetryAfter: time.Now().Add(time.Minute)}
	}
	return Snapshot{Provider: provider, BoardKey: key, Mode: "mock", Data: []byte(`{"jobs":[{"id":1,"title":"Engineer"}]}`)}, nil
}

func TestDispatchPipelineKeepsOtherBoardsMoving(t *testing.T) {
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
	var companyID int64
	suffix := time.Now().UnixNano()
	if err = db.QueryRowContext(ctx, `INSERT INTO companies(name,domain) VALUES('pipeline fixture',$1) RETURNING id`, fmt.Sprintf("pipeline-%d.invalid", suffix)).Scan(&companyID); err != nil {
		t.Fatal(err)
	}
	defer func() {
		db.ExecContext(ctx, `DELETE FROM board_poll_snapshots WHERE run_id IN (SELECT r.id FROM board_poll_runs r JOIN ats_boards b ON b.id=r.board_id WHERE b.company_id=$1)`, companyID)
		db.ExecContext(ctx, `DELETE FROM board_poll_runs WHERE board_id IN (SELECT id FROM ats_boards WHERE company_id=$1)`, companyID)
		db.ExecContext(ctx, `DELETE FROM board_poll_schedule WHERE board_id IN (SELECT id FROM ats_boards WHERE company_id=$1)`, companyID)
		db.ExecContext(ctx, `DELETE FROM ats_boards WHERE company_id=$1`, companyID)
		db.ExecContext(ctx, `DELETE FROM companies WHERE id=$1`, companyID)
	}()
	for i := 0; i < 3; i++ {
		var id int64
		if err = db.QueryRowContext(ctx, `INSERT INTO ats_boards(company_id,provider,board_key,state) VALUES($1,'greenhouse',$2,'verified') RETURNING id`, companyID, fmt.Sprintf("pipeline%d_%d", suffix, i)).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if _, err = db.ExecContext(ctx, `INSERT INTO board_poll_schedule(board_id) VALUES($1)`, id); err != nil {
			t.Fatal(err)
		}
	}
	source := &dispatchFixtureSource{}
	err = Dispatch(ctx, db, 2, 3, time.Minute, func(ctx context.Context, lease Lease) error {
		return RunLive(ctx, db, lease, source, "pipeline-test", "T1", time.Hour, RetryPolicy{SourceMode: "mock", Base: time.Second, Maximum: time.Minute, MaxFailures: 3}, func(context.Context) error { return nil }, func(context.Context, *sql.Tx) error { return nil })
	})
	if err == nil || source.calls.Load() != 3 {
		t.Fatalf("calls=%d error=%v", source.calls.Load(), err)
	}
	var runs, snapshots int
	if err = db.QueryRowContext(ctx, `SELECT count(*) FROM board_poll_runs r JOIN ats_boards b ON b.id=r.board_id WHERE b.company_id=$1`, companyID).Scan(&runs); err != nil {
		t.Fatal(err)
	}
	if err = db.QueryRowContext(ctx, `SELECT count(*) FROM board_poll_snapshots s JOIN board_poll_runs r ON r.id=s.run_id JOIN ats_boards b ON b.id=r.board_id WHERE b.company_id=$1`, companyID).Scan(&snapshots); err != nil {
		t.Fatal(err)
	}
	if runs != 3 || snapshots != 2 {
		t.Fatalf("runs=%d snapshots=%d", runs, snapshots)
	}
}
