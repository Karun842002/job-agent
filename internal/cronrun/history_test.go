package cronrun

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

func TestHistoryLifecycle(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var token [16]byte
	if _, err = rand.Read(token[:]); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	run := Run{ID: hex.EncodeToString(token[:]), Job: "poll-boards", Host: "test", TraceID: "test", DueAt: now, StartedAt: now}
	ctx := context.Background()
	if err = Start(ctx, db, run); err != nil {
		t.Fatal(err)
	}
	defer db.ExecContext(ctx, `DELETE FROM cron_runs WHERE run_id=$1`, run.ID)
	var outcome string
	if err = db.QueryRowContext(ctx, `SELECT outcome FROM cron_runs WHERE run_id=$1`, run.ID).Scan(&outcome); err != nil || outcome != "RUNNING" {
		t.Fatalf("running=%s error=%v", outcome, err)
	}
	if err = Finish(ctx, db, run.ID, now.Add(time.Second), "FAILED", "exit_nonzero"); err != nil {
		t.Fatal(err)
	}
	if err = Finish(ctx, db, run.ID, now.Add(time.Second), "SUCCESS", ""); err == nil {
		t.Fatal("second finish accepted")
	}
	if err = db.QueryRowContext(ctx, `SELECT outcome FROM cron_runs WHERE run_id=$1`, run.ID).Scan(&outcome); err != nil || outcome != "FAILED" {
		t.Fatalf("outcome=%s error=%v", outcome, err)
	}
}

func TestWrapperRecordsChildFailure(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var token [16]byte
	if _, err = rand.Read(token[:]); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	run := Run{ID: hex.EncodeToString(token[:]), Job: "poll-boards", Host: "test", TraceID: "test", DueAt: now, StartedAt: now}
	defer db.Exec(`DELETE FROM cron_runs WHERE run_id=$1`, run.ID)
	path := filepath.Join(t.TempDir(), "cron.jsonl")
	code, err := Execute(context.Background(), db, run, path, "/bin/sh", []string{"-c", "kill -KILL $$"})
	if err != nil || code == 0 {
		t.Fatalf("code=%d err=%v", code, err)
	}
	var outcome string
	if err = db.QueryRow(`SELECT outcome FROM cron_runs WHERE run_id=$1`, run.ID).Scan(&outcome); err != nil || outcome != "FAILED" {
		t.Fatalf("outcome=%s error=%v", outcome, err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if lines := strings.Split(strings.TrimSpace(string(data)), "\n"); len(lines) != 2 {
		t.Fatalf("expected start and finish, got %d", len(lines))
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("permissions: %v %v", info, err)
	}
}

func TestWrapperRejectsInsecureLogBeforeStartingRun(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	path := filepath.Join(t.TempDir(), "insecure.jsonl")
	if err = os.WriteFile(path, nil, 0644); err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	run := Run{ID: "insecure-test", Job: "poll-boards", Host: "test", TraceID: "test", DueAt: now, StartedAt: now}
	if _, err = Execute(context.Background(), db, run, path, "/bin/true", nil); err == nil {
		t.Fatal("insecure log accepted")
	}
	var count int
	if err = db.QueryRow(`SELECT count(*) FROM cron_runs WHERE run_id=$1`, run.ID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("run count %d error %v", count, err)
	}
}

func TestWrapperRecordsFailureToStart(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var token [16]byte
	if _, err = rand.Read(token[:]); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	run := Run{ID: hex.EncodeToString(token[:]), Job: "poll-boards", Host: "test", TraceID: "test", DueAt: now, StartedAt: now}
	defer db.Exec(`DELETE FROM cron_runs WHERE run_id=$1`, run.ID)
	code, err := Execute(context.Background(), db, run, filepath.Join(t.TempDir(), "cron.jsonl"), "/nonexistent-job-agent-command", nil)
	if err != nil || code == 0 {
		t.Fatalf("code=%d error=%v", code, err)
	}
	var outcome, class string
	if err = db.QueryRow(`SELECT outcome,error_class FROM cron_runs WHERE run_id=$1`, run.ID).Scan(&outcome, &class); err != nil || outcome != "FAILED" || class != "start_failed" {
		t.Fatalf("outcome=%s class=%s error=%v", outcome, class, err)
	}
}

func TestWrapperRecordsCancellation(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var token [16]byte
	if _, err = rand.Read(token[:]); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	run := Run{ID: hex.EncodeToString(token[:]), Job: "poll-boards", Host: "test", TraceID: "test", DueAt: now, StartedAt: now}
	defer db.Exec(`DELETE FROM cron_runs WHERE run_id=$1`, run.ID)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	code, err := Execute(ctx, db, run, filepath.Join(t.TempDir(), "cron.jsonl"), "/bin/sleep", []string{"5"})
	if err != nil || code == 0 {
		t.Fatalf("code=%d error=%v", code, err)
	}
	var outcome string
	if err = db.QueryRow(`SELECT outcome FROM cron_runs WHERE run_id=$1`, run.ID).Scan(&outcome); err != nil || outcome != "FAILED" {
		t.Fatalf("outcome=%s error=%v", outcome, err)
	}
}
