package boardpoll

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"

	"karun.tech/jobagent/internal/audit"
	"karun.tech/jobagent/internal/policy"
)

func TestClaimDueConcurrentAndExpired(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ctx := context.Background()
	var companyID, boardID int64
	err = db.QueryRowContext(ctx, `INSERT INTO companies(name,domain) VALUES('lease fixture', $1) RETURNING id`, time.Now().Format("20060102150405.000000000")+".invalid").Scan(&companyID)
	if err != nil {
		t.Fatal(err)
	}
	err = db.QueryRowContext(ctx, `INSERT INTO ats_boards(company_id,provider,board_key) VALUES($1,'greenhouse',$2) RETURNING id`, companyID, "lease"+time.Now().Format("150405000000000")).Scan(&boardID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.ExecContext(ctx, `DELETE FROM poll_browser_exceptions WHERE board_id=$1`, boardID)
		db.ExecContext(ctx, `DELETE FROM board_poll_snapshots WHERE run_id IN (SELECT id FROM board_poll_runs WHERE board_id=$1)`, boardID)
		db.ExecContext(ctx, `DELETE FROM board_poll_runs WHERE board_id=$1`, boardID)
		db.ExecContext(ctx, `DELETE FROM board_poll_schedule WHERE board_id=$1`, boardID)
		db.ExecContext(ctx, `DELETE FROM ats_boards WHERE id=$1`, boardID)
		db.ExecContext(ctx, `DELETE FROM companies WHERE id=$1`, companyID)
	})
	if _, err = db.ExecContext(ctx, `UPDATE ats_boards SET state='verified' WHERE id=$1`, boardID); err != nil {
		t.Fatal(err)
	}
	added, err := EnsureSchedules(ctx, db)
	if err != nil || added != 1 {
		t.Fatalf("schedules added=%d error=%v", added, err)
	}
	added, err = EnsureSchedules(ctx, db)
	if err != nil || added != 0 {
		t.Fatalf("repeated schedules added=%d error=%v", added, err)
	}
	if _, err = db.ExecContext(ctx, `UPDATE ats_boards SET state='inactive' WHERE id=$1`, boardID); err != nil {
		t.Fatal(err)
	}
	if _, err = ClaimDue(ctx, db, time.Minute); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("inactive board claimed: %v", err)
	}
	if _, err = db.ExecContext(ctx, `UPDATE ats_boards SET state='verified' WHERE id=$1`, boardID); err != nil {
		t.Fatal(err)
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := QueueBrowserException(ctx, tx, boardID, "https://example.invalid/careers", "test", "dynamic"); err != nil {
			tx.Rollback()
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var exceptions int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM poll_browser_exceptions WHERE board_id=$1`, boardID).Scan(&exceptions); err != nil || exceptions != 1 {
		t.Fatalf("exceptions=%d error=%v", exceptions, err)
	}

	var wg sync.WaitGroup
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _, err := ClaimDue(ctx, db, time.Minute); results <- err }()
	}
	wg.Wait()
	close(results)
	successes, empty := 0, 0
	for err := range results {
		if err == nil {
			successes++
		} else if errors.Is(err, sql.ErrNoRows) {
			empty++
		} else {
			t.Fatal(err)
		}
	}
	if successes != 1 || empty != 1 {
		t.Fatalf("success=%d empty=%d", successes, empty)
	}
	if _, err = db.ExecContext(ctx, `UPDATE board_poll_schedule SET lease_expires_at=now()-interval '1 second' WHERE board_id=$1`, boardID); err != nil {
		t.Fatal(err)
	}
	reclaimed, err := ClaimDue(ctx, db, time.Minute)
	if err != nil {
		t.Fatalf("reclaim: %v", err)
	}
	var policyID int64
	if err := db.QueryRowContext(ctx, `INSERT INTO effective_step_policies(step_key,policy_version,inputs,mode,reason) SELECT 'poll_jobs',version,'{}','AUDIT','fixture' FROM policy_versions ORDER BY version DESC LIMIT 1 RETURNING id`).Scan(&policyID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.ExecContext(ctx, `DELETE FROM audit_previews WHERE policy_snapshot_id=$1`, policyID)
		db.ExecContext(ctx, `DELETE FROM effective_step_policies WHERE id=$1`, policyID)
	})
	preview := audit.Preview{PolicySnapshotID: policyID, StepRunID: "test-poll", Diff: []byte(`{"outcome":"shadow"}`)}
	if err := SaveAuditPreview(ctx, db, reclaimed, preview, func(context.Context, *sql.Tx) error { return nil }); err != nil {
		t.Fatal(err)
	}
	var previews, snapshotsBefore int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM audit_previews WHERE policy_snapshot_id=$1`, policyID).Scan(&previews); err != nil || previews != 1 {
		t.Fatalf("previews=%d error=%v", previews, err)
	}
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM board_poll_snapshots s JOIN board_poll_runs r ON r.id=s.run_id WHERE r.board_id=$1`, boardID).Scan(&snapshotsBefore); err != nil || snapshotsBefore != 0 {
		t.Fatalf("audit snapshots=%d error=%v", snapshotsBefore, err)
	}
	stale := reclaimed
	stale.Token = "old-token"
	if err := Release(ctx, db, stale, time.Now().Add(time.Hour)); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("stale release: %v", err)
	}
	now := time.Now()
	cacheDir := t.TempDir()
	if err := os.Mkdir(filepath.Join(cacheDir, reclaimed.Provider), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, reclaimed.Provider, reclaimed.BoardKey+".json"), []byte(`{"jobs":[{"id":12,"title":"Engineer"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	source, err := NewSource(SourceConfig{Mode: "cached", CacheDir: cacheDir})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := source.Fetch(ctx, reclaimed.Provider, reclaimed.BoardKey)
	if err != nil {
		t.Fatal(err)
	}
	completion := Completion{Lease: reclaimed, Snapshot: snapshot, StartedAt: now, FinishedAt: now, NextDue: now.Add(time.Hour), TraceID: "trace", CompanyTier: "T1"}
	if _, err := db.ExecContext(ctx, `UPDATE ats_boards SET state='inactive' WHERE id=$1`, boardID); err != nil {
		t.Fatal(err)
	}
	if err := Complete(ctx, db, completion, func(context.Context, *sql.Tx) error { return nil }); err == nil {
		t.Fatal("inactive board snapshot accepted")
	}
	if _, err := db.ExecContext(ctx, `UPDATE ats_boards SET state='verified' WHERE id=$1`, boardID); err != nil {
		t.Fatal(err)
	}
	mismatch := completion
	mismatch.Lease.BoardKey = "other"
	mismatch.Snapshot.BoardKey = "other"
	if err := Complete(ctx, db, mismatch, func(context.Context, *sql.Tx) error { return nil }); err == nil {
		t.Fatal("mismatched board identity accepted")
	}
	deny := func(context.Context, *sql.Tx) error { return errors.New("denied") }
	if err := Complete(ctx, db, completion, deny); err == nil {
		t.Fatal("denied completion succeeded")
	}
	var count int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM board_poll_runs WHERE board_id=$1`, boardID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("denial persisted run: %d %v", count, err)
	}
	expire := func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE board_poll_schedule SET lease_expires_at=clock_timestamp()-interval '1 second' WHERE board_id=$1`, boardID)
		return err
	}
	if err := Complete(ctx, db, completion, expire); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("expired during commit: %v", err)
	}
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM board_poll_runs WHERE board_id=$1`, boardID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("expired completion persisted run: %d %v", count, err)
	}
	allow := func(context.Context, *sql.Tx) error { return nil }
	if err := Complete(ctx, db, completion, allow); err != nil {
		t.Fatalf("complete: %v", err)
	}
	if err := Complete(ctx, db, completion, allow); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("duplicate completion: %v", err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE board_poll_runs SET outcome='rewritten' WHERE board_id=$1`, boardID); err == nil {
		t.Fatal("poll run update succeeded")
	}
	if _, err := db.ExecContext(ctx, `UPDATE board_poll_snapshots SET is_live_observation=true WHERE run_id IN (SELECT id FROM board_poll_runs WHERE board_id=$1)`, boardID); err == nil {
		t.Fatal("snapshot update succeeded")
	}
	var stored []byte
	if err := db.QueryRowContext(ctx, `SELECT s.payload FROM board_poll_snapshots s JOIN board_poll_runs r ON r.id=s.run_id WHERE r.board_id=$1`, boardID).Scan(&stored); err != nil || !bytes.Equal(stored, completion.Snapshot.Data) {
		t.Fatalf("snapshot bytes changed: %s %v", stored, err)
	}
	var checksum string
	if err := db.QueryRowContext(ctx, `SELECT s.content_sha256 FROM board_poll_snapshots s JOIN board_poll_runs r ON r.id=s.run_id WHERE r.board_id=$1`, boardID).Scan(&checksum); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(stored)
	if checksum != hex.EncodeToString(digest[:]) {
		t.Fatal("stored checksum does not match snapshot bytes")
	}
	var live bool
	if err := db.QueryRowContext(ctx, `SELECT s.is_live_observation FROM board_poll_snapshots s JOIN board_poll_runs r ON r.id=s.run_id WHERE r.board_id=$1`, boardID).Scan(&live); err != nil || live {
		t.Fatalf("cached provenance: live=%t err=%v", live, err)
	}
	if _, err := ClaimDue(ctx, db, time.Minute); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("released board became due early: %v", err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE board_poll_schedule SET next_due_at=now() WHERE board_id=$1`, boardID); err != nil {
		t.Fatal(err)
	}
	failureLease, err := ClaimDue(ctx, db, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	failure := Failure{Lease: failureLease, StartedAt: now, FinishedAt: now, NextDue: now.Add(time.Hour), SourceMode: "live", StepMode: "LIVE", Outcome: "rate_limited", RetryClass: "retryable", TraceID: "trace", CompanyTier: "T1", DeadLetter: true}
	if err := RecordFailure(ctx, db, failure); err != nil {
		t.Fatal(err)
	}
	if err := RecordFailure(ctx, db, failure); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("duplicate failure: %v", err)
	}
	var failures, snapshots int
	var dead bool
	if err := db.QueryRowContext(ctx, `SELECT consecutive_failures,dead_lettered_at IS NOT NULL FROM board_poll_schedule WHERE board_id=$1`, boardID).Scan(&failures, &dead); err != nil || failures != 1 || !dead {
		t.Fatalf("schedule failure count=%d dead=%t error=%v", failures, dead, err)
	}
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM board_poll_snapshots s JOIN board_poll_runs r ON r.id=s.run_id WHERE r.board_id=$1`, boardID).Scan(&snapshots); err != nil || snapshots != 1 {
		t.Fatalf("snapshot count=%d error=%v", snapshots, err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE board_poll_schedule SET dead_lettered_at=NULL,next_due_at=now() WHERE board_id=$1`, boardID); err != nil {
		t.Fatal(err)
	}
	pipelineLease, err := ClaimDue(ctx, db, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err := RunLive(ctx, db, pipelineLease, source, "pipeline-trace", "T1", time.Hour, RetryPolicy{SourceMode: "cached", Base: time.Second, Maximum: time.Minute, MaxFailures: 3}, func(context.Context) error { return nil }, allow); err != nil {
		t.Fatalf("offline pipeline: %v", err)
	}
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM board_poll_snapshots s JOIN board_poll_runs r ON r.id=s.run_id WHERE r.board_id=$1`, boardID).Scan(&snapshots); err != nil || snapshots != 2 {
		t.Fatalf("pipeline snapshots=%d error=%v", snapshots, err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE board_poll_schedule SET next_due_at=now() WHERE board_id=$1`, boardID); err != nil {
		t.Fatal(err)
	}
	failedLease, err := ClaimDue(ctx, db, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	retryAt := time.Now().Add(10 * time.Minute).Truncate(time.Second)
	providerErr := &ProviderError{Status: 429, RetryAfter: retryAt}
	err = RunLive(ctx, db, failedLease, errorSource{err: providerErr}, "retry-trace", "T1", time.Hour, RetryPolicy{SourceMode: "mock", Base: time.Second, Maximum: time.Minute, MaxFailures: 3}, func(context.Context) error { return nil }, allow)
	if !errors.Is(err, providerErr) {
		t.Fatalf("provider failure: %v", err)
	}
	var due time.Time
	if err := db.QueryRowContext(ctx, `SELECT next_due_at FROM board_poll_schedule WHERE board_id=$1`, boardID).Scan(&due); err != nil || due.Before(retryAt) {
		t.Fatalf("retry due=%v want >=%v error=%v", due, retryAt, err)
	}
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM board_poll_snapshots s JOIN board_poll_runs r ON r.id=s.run_id WHERE r.board_id=$1`, boardID).Scan(&snapshots); err != nil || snapshots != 2 {
		t.Fatalf("failed poll changed snapshots=%d error=%v", snapshots, err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE board_poll_schedule SET next_due_at=now(),dead_lettered_at=NULL WHERE board_id=$1`, boardID); err != nil {
		t.Fatal(err)
	}
	timeoutLease, err := ClaimDue(ctx, db, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	err = RunLive(ctx, db, timeoutLease, errorSource{err: context.DeadlineExceeded}, "timeout-trace", "T1", time.Hour, RetryPolicy{SourceMode: "mock", Base: time.Second, Maximum: time.Minute, MaxFailures: 10}, func(context.Context) error { return nil }, allow)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timeout: %v", err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE board_poll_schedule SET next_due_at=now(),dead_lettered_at=NULL WHERE board_id=$1`, boardID); err != nil {
		t.Fatal(err)
	}
	deniedLease, err := ClaimDue(ctx, db, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	err = RunLive(ctx, db, deniedLease, errorSource{err: policy.ErrCapabilityDenied}, "denied-trace", "T1", time.Hour, RetryPolicy{SourceMode: "live", Base: time.Second, Maximum: time.Minute, MaxFailures: 10}, func(context.Context) error { return nil }, allow)
	if !errors.Is(err, policy.ErrCapabilityDenied) {
		t.Fatalf("denial: %v", err)
	}
	var deniedClass string
	if err := db.QueryRowContext(ctx, `SELECT retry_class FROM board_poll_runs WHERE lease_token=$1`, deniedLease.Token).Scan(&deniedClass); err != nil || deniedClass != "access_denied" {
		t.Fatalf("denied class=%s error=%v", deniedClass, err)
	}
	for _, test := range []struct {
		status int
		class  string
		dead   bool
	}{{500, "transient", false}, {404, "permanent", true}, {403, "access_denied", true}} {
		if _, err := db.ExecContext(ctx, `UPDATE board_poll_schedule SET next_due_at=now(),dead_lettered_at=NULL WHERE board_id=$1`, boardID); err != nil {
			t.Fatal(err)
		}
		lease, err := ClaimDue(ctx, db, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		providerErr := &ProviderError{Status: test.status}
		err = RunLive(ctx, db, lease, errorSource{err: providerErr}, "failure-trace", "T1", time.Hour, RetryPolicy{SourceMode: "mock", Base: time.Second, Maximum: time.Minute, MaxFailures: 10}, func(context.Context) error { return nil }, allow)
		if !errors.Is(err, providerErr) {
			t.Fatalf("status %d: %v", test.status, err)
		}
		var gotClass string
		var gotDead bool
		if err := db.QueryRowContext(ctx, `SELECT r.retry_class,s.dead_lettered_at IS NOT NULL FROM board_poll_runs r JOIN board_poll_schedule s ON s.board_id=r.board_id WHERE r.lease_token=$1`, lease.Token).Scan(&gotClass, &gotDead); err != nil || gotClass != test.class || gotDead != test.dead {
			t.Fatalf("status=%d class=%s dead=%t error=%v", test.status, gotClass, gotDead, err)
		}
	}

	deadLetters, err := ListDeadLetters(ctx, db, boardID-1)
	if err != nil || len(deadLetters) == 0 || deadLetters[0].BoardID != boardID || deadLetters[0].LastRetryClass != "access_denied" {
		t.Fatalf("dead letter review=%+v error=%v", deadLetters, err)
	}
	var blocked int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM poll_browser_exceptions WHERE board_id=$1 AND reason='provider_access_blocked'`, boardID).Scan(&blocked); err != nil || blocked != 1 {
		t.Fatalf("blocked exceptions=%d error=%v", blocked, err)
	}

}
