package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"log/slog"
	"os"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"karun.tech/jobagent/internal/boardpoll"
	"karun.tech/jobagent/internal/catalog"
)

func pollBoards(ctx context.Context) error {
	dsn, mode := os.Getenv("DATABASE_URL"), os.Getenv("POLL_SOURCE")
	if dsn == "" || (mode != "mock" && mode != "cached" && mode != "live") {
		return errors.New("DATABASE_URL and POLL_SOURCE (mock, cached or live) are required")
	}
	grace := 24 * time.Hour
	if configured := os.Getenv("CATALOG_CLOSURE_GRACE"); configured != "" {
		var err error
		grace, err = time.ParseDuration(configured)
		if err != nil || grace <= 0 {
			return errors.New("CATALOG_CLOSURE_GRACE must be a positive duration")
		}
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(8)
	var id [16]byte
	if _, err = rand.Read(id[:]); err != nil {
		return err
	}
	trace := hex.EncodeToString(id[:])
	config := boardpoll.ProcessConfig{SourceMode: mode, CacheDir: os.Getenv("POLL_CACHE_DIR"), MockURL: os.Getenv("POLL_MOCK_URL"), TraceID: trace, Interval: 30 * time.Minute, ProviderSpacing: time.Second, Retry: boardpoll.RetryPolicy{Base: time.Minute, Maximum: time.Hour, MaxFailures: 5}}
	if mode == "mock" && config.MockURL == "" || mode == "cached" && config.CacheDir == "" {
		return errors.New("mock URL or cache directory is required for the selected source")
	}
	if _, err = boardpoll.EnsureSchedules(ctx, db); err != nil {
		return err
	}
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	pollErr := boardpoll.Dispatch(ctx, db, 4, 100, 2*time.Minute, func(ctx context.Context, lease boardpoll.Lease) error {
		runErr := boardpoll.ProcessBoard(ctx, db, lease, config)
		var tier, step, outcome, retry string
		logErr := db.QueryRowContext(ctx, `SELECT company_tier,step_mode,outcome,retry_class FROM board_poll_runs WHERE lease_token=$1`, lease.Token).Scan(&tier, &step, &outcome, &retry)
		if logErr != nil {
			outcome = "unrecorded"
			retry = "unknown"
		}
		logger.Info("board poll", "provider", lease.Provider, "board_id", lease.BoardID, "tier", tier, "mode", step, "source_mode", mode, "trace_id", trace, "outcome", outcome, "retry_class", retry)
		return runErr
	})
	ingestErr := catalog.IngestPending(ctx, db, grace, 100)
	return errors.Join(pollErr, ingestErr)
}
