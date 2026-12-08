package boardpoll

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"
)

type countingSource struct{ calls int }

func (s *countingSource) Fetch(context.Context, string, string) (Snapshot, error) {
	s.calls++
	return Snapshot{}, nil
}

func TestRunLiveDenialPreventsSourceRead(t *testing.T) {
	source := &countingSource{}
	denied := errors.New("denied")
	db, err := sql.Open("pgx", "postgres://invalid")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	err = RunLive(context.Background(), db, Lease{BoardID: 1, Token: "token", Provider: "greenhouse", BoardKey: "example", ExpiresAt: time.Now().Add(time.Minute)}, source, "trace", "T1", time.Hour, RetryPolicy{SourceMode: "cached", Base: time.Second, Maximum: time.Minute, MaxFailures: 3}, func(context.Context) error { return denied }, func(context.Context, *sql.Tx) error { return nil })
	if !errors.Is(err, denied) || source.calls != 0 {
		t.Fatalf("error=%v calls=%d", err, source.calls)
	}
}

func TestRunLiveRejectsInvalidLeaseBeforeRead(t *testing.T) {
	source := &countingSource{}
	db, err := sql.Open("pgx", "postgres://invalid")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	err = RunLive(context.Background(), db, Lease{}, source, "trace", "T1", time.Hour, RetryPolicy{SourceMode: "cached", Base: time.Second, Maximum: time.Minute, MaxFailures: 3}, func(context.Context) error { return nil }, func(context.Context, *sql.Tx) error { return nil })
	if err == nil || source.calls != 0 {
		t.Fatalf("invalid lease: error=%v calls=%d", err, source.calls)
	}
}

type errorSource struct{ err error }

func (s errorSource) Fetch(context.Context, string, string) (Snapshot, error) {
	return Snapshot{}, s.err
}
