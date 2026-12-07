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
	err := RunLive(context.Background(), nil, Lease{}, source, "trace", "T1", time.Hour, func(context.Context) error { return denied }, func(context.Context, *sql.Tx) error { return nil })
	if !errors.Is(err, denied) || source.calls != 0 {
		t.Fatalf("error=%v calls=%d", err, source.calls)
	}
}
