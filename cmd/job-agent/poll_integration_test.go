package main

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"sync/atomic"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"karun.tech/jobagent/internal/boardpoll"
)

func TestPollBoardsCachedModes(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	admin, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	schema := fmt.Sprintf("polltest_%d", time.Now().UnixNano())
	if _, err = admin.Exec(`CREATE SCHEMA ` + schema); err != nil {
		t.Fatal(err)
	}
	defer admin.Exec(`DROP SCHEMA ` + schema + ` CASCADE`)
	uri, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	query := uri.Query()
	query.Set("search_path", schema)
	uri.RawQuery = query.Encode()
	db, err := sql.Open("pgx", uri.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	files, err := filepath.Glob("../../migrations/*.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(files)
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec(string(data)); err != nil {
			t.Fatalf("migration %s: %v", file, err)
		}
	}
	setup := []string{
		`INSERT INTO policy_tiers(id,axis,name,enabled,version,settings) VALUES ('TEST','company','Test',true,1,'{"poll_interval":"1h"}'),('ROLE','role','Role',true,1,'{}')`,
		`INSERT INTO companies(name,domain,company_tier_id) VALUES('Test','test.invalid','TEST')`,
		`INSERT INTO ats_boards(company_id,provider,board_key,state) SELECT id,'greenhouse','test','verified' FROM companies WHERE domain='test.invalid'`,
		`INSERT INTO role_families(name,role_tier_id) VALUES('Engineer','ROLE')`,
		`UPDATE policy_versions SET global_enabled=true WHERE version=1`,
		`UPDATE step_defaults SET mode='LIVE' WHERE policy_version=1 AND step_key IN ('poll_jobs','normalise_jobs')`,
		`INSERT INTO source_policies(source,poll_allowed) VALUES('boards-api.greenhouse.io',true),('board:greenhouse:test',true)`,
	}
	for _, statement := range setup {
		if _, err = db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	cache := t.TempDir()
	if err = os.Mkdir(filepath.Join(cache, "greenhouse"), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(cache, "greenhouse", "test.json"), []byte(`{"jobs":[{"id":123,"title":"Engineer"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DATABASE_URL", uri.String())
	t.Setenv("POLL_SOURCE", "cached")
	t.Setenv("POLL_CACHE_DIR", cache)
	for _, mode := range []string{"LIVE", "AUDIT", "OFF"} {
		if _, err = db.Exec(`UPDATE step_defaults SET mode=$1 WHERE policy_version=1 AND step_key='poll_jobs'`, mode); err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec(`UPDATE board_poll_schedule SET next_due_at=now()`); err != nil {
			t.Fatal(err)
		}
		if code := run([]string{"poll-boards", "--once"}); code != 0 {
			t.Fatalf("%s: command returned %d", mode, code)
		}
		var got, outcome string
		if err = db.QueryRow(`SELECT step_mode,outcome FROM board_poll_runs ORDER BY id DESC LIMIT 1`).Scan(&got, &outcome); err != nil {
			t.Fatal(err)
		}
		want := map[string]string{"LIVE": "success", "AUDIT": "preview", "OFF": "skipped"}[mode]
		if got != mode || outcome != want {
			t.Fatalf("%s: mode=%s outcome=%s", mode, got, outcome)
		}
	}
	var lag time.Duration
	var seconds float64
	if err = db.QueryRow(`SELECT extract(epoch FROM (next_due_at - now())) FROM board_poll_schedule`).Scan(&seconds); err != nil {
		t.Fatal(err)
	}
	lag = time.Duration(seconds * float64(time.Second))
	if lag < 59*time.Minute || lag > 61*time.Minute {
		t.Fatalf("tier interval=%s", lag)
	}
	var calls atomic.Int32
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer mock.Close()
	t.Setenv("POLL_SOURCE", "mock")
	t.Setenv("POLL_MOCK_URL", mock.URL)
	if _, err = db.Exec(`UPDATE board_poll_schedule SET next_due_at=now()`); err != nil {
		t.Fatal(err)
	}
	if code := run([]string{"poll-boards", "--once"}); code != 0 {
		t.Fatalf("OFF mode returned %d", code)
	}
	if _, err = db.Exec(`UPDATE step_defaults SET mode='LIVE' WHERE policy_version=1 AND step_key='poll_jobs'`); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`UPDATE source_policies SET poll_allowed=false WHERE source='board:greenhouse:test'`); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`UPDATE board_poll_schedule SET next_due_at=now()`); err != nil {
		t.Fatal(err)
	}
	if code := run([]string{"poll-boards", "--once"}); code != 0 {
		t.Fatalf("denied source returned %d", code)
	}
	if calls.Load() != 0 {
		t.Fatalf("forbidden provider requests=%d", calls.Load())
	}
	var reason string
	if err = db.QueryRow(`SELECT retry_class FROM board_poll_runs ORDER BY id DESC LIMIT 1`).Scan(&reason); err != nil || reason != "source_denied" {
		t.Fatalf("skip reason=%q error=%v", reason, err)
	}
	if _, err = db.Exec(`UPDATE source_policies SET poll_allowed=true WHERE source='board:greenhouse:test'`); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`UPDATE step_defaults SET mode='AUDIT' WHERE policy_version=1 AND step_key='poll_jobs'`); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`UPDATE board_poll_schedule SET next_due_at=now()`); err != nil {
		t.Fatal(err)
	}
	if code := run([]string{"poll-boards", "--once"}); code == 0 {
		t.Fatal("failed audit fetch succeeded")
	}
	var failures int
	var dead bool
	if err = db.QueryRow(`SELECT consecutive_failures,dead_lettered_at IS NOT NULL FROM board_poll_schedule`).Scan(&failures, &dead); err != nil || failures != 0 || dead {
		t.Fatalf("audit changed live failure state: count=%d dead=%t error=%v", failures, dead, err)
	}
	if _, err = db.Exec(`UPDATE step_defaults SET mode='LIVE' WHERE policy_version=1 AND step_key='poll_jobs'`); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`UPDATE source_policies SET poll_allowed=true WHERE source='board:greenhouse:test'`); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`UPDATE board_poll_schedule SET next_due_at=now()`); err != nil {
		t.Fatal(err)
	}
	changes := make(chan error, 1)
	changingMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, err := db.Exec(`UPDATE step_defaults SET mode='OFF' WHERE policy_version=1 AND step_key='poll_jobs'`)
		changes <- err
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"jobs":[{"id":456,"title":"Changed"}]}`))
	}))
	defer changingMock.Close()
	t.Setenv("POLL_MOCK_URL", changingMock.URL)
	if code := run([]string{"poll-boards", "--once"}); code == 0 {
		t.Fatal("policy change during fetch succeeded")
	}
	if err := <-changes; err != nil {
		t.Fatal(err)
	}
	for _, failureCase := range []struct {
		name      string
		status    int
		body      string
		exception string
	}{
		{"rate_limit", 429, "", ""}, {"server_error", 500, "", ""}, {"partial", 200, `{"jobs":[{"title":"Missing identity"}]}`, ""}, {"duplicate", 200, `{"jobs":[{"id":1,"title":"Engineer"},{"id":1,"title":"Engineer"}]}`, ""}, {"blocked", 403, "", "provider_access_blocked"}, {"dynamic", 200, "<!DOCTYPE html><html></html>", "dynamic_board"},
	} {
		if _, err = db.Exec(`UPDATE step_defaults SET mode='LIVE' WHERE policy_version=1 AND step_key='poll_jobs'`); err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec(`UPDATE board_poll_schedule SET next_due_at=now(),lease_token=NULL,lease_expires_at=NULL,dead_lettered_at=NULL,consecutive_failures=0`); err != nil {
			t.Fatal(err)
		}
		provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if failureCase.status == 429 {
				w.Header().Set("Retry-After", "600")
			}
			w.WriteHeader(failureCase.status)
			_, _ = w.Write([]byte(failureCase.body))
		}))
		t.Setenv("POLL_MOCK_URL", provider.URL)
		code := run([]string{"poll-boards", "--once"})
		provider.Close()
		if code == 0 {
			t.Fatalf("%s succeeded", failureCase.name)
		}
		var count int
		if err = db.QueryRow(`SELECT count(*) FROM board_poll_snapshots`).Scan(&count); err != nil || count != 1 {
			t.Fatalf("%s snapshots=%d error=%v", failureCase.name, count, err)
		}
		if failureCase.status == 429 {
			var due float64
			if err = db.QueryRow(`SELECT extract(epoch FROM (next_due_at-now())) FROM board_poll_schedule`).Scan(&due); err != nil || due < 590 {
				t.Fatalf("rate limit retry=%f error=%v", due, err)
			}
		}
		if failureCase.name == "blocked" {
			var boardID int64
			if err = db.QueryRow(`SELECT id FROM ats_boards WHERE board_key='test'`).Scan(&boardID); err != nil {
				t.Fatal(err)
			}
			if err = boardpoll.RetryDeadLetter(context.Background(), db, boardID); err != nil {
				t.Fatal(err)
			}
			var events int
			if err = db.QueryRow(`SELECT count(*) FROM audit_events WHERE event_name='board_poll_requeued'`).Scan(&events); err != nil || events != 1 {
				t.Fatalf("requeue events=%d error=%v", events, err)
			}
		}
		if failureCase.exception != "" {
			if err = db.QueryRow(`SELECT count(*) FROM poll_browser_exceptions WHERE reason=$1`, failureCase.exception).Scan(&count); err != nil || count != 1 {
				t.Fatalf("exception count=%d error=%v", count, err)
			}
		}
	}
	var catalogJobs int
	if err = db.QueryRow(`SELECT count(*) FROM jobs WHERE source_class='offline'`).Scan(&catalogJobs); err != nil || catalogJobs != 1 {
		t.Fatalf("cached catalog jobs=%d error=%v", catalogJobs, err)
	}
	var snapshots, previews int
	if err = db.QueryRow(`SELECT count(*) FROM board_poll_snapshots`).Scan(&snapshots); err != nil {
		t.Fatal(err)
	}
	if err = db.QueryRow(`SELECT count(*) FROM audit_previews`).Scan(&previews); err != nil {
		t.Fatal(err)
	}
	if snapshots != 1 || previews != 1 {
		t.Fatalf("snapshots=%d previews=%d", snapshots, previews)
	}
	var live bool
	if err = db.QueryRow(`SELECT is_live_observation FROM board_poll_snapshots`).Scan(&live); err != nil || live {
		t.Fatalf("cached observation live=%t error=%v", live, err)
	}

	if _, err = db.Exec(`UPDATE ats_boards SET state='inactive' WHERE board_key='test'`); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO ats_boards(company_id,provider,board_key,state) SELECT id,'ashby','test','verified' FROM companies WHERE domain='test.invalid'`); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO source_policies(source,poll_allowed) VALUES('api.ashbyhq.com',true),('board:ashby:test',true)`); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`UPDATE step_defaults SET mode='LIVE' WHERE policy_version=1 AND step_key='poll_jobs'`); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(filepath.Join(cache, "ashby"), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(cache, "ashby", "test.json"), []byte(`{"jobs":[{"id":"job1","title":"Engineer","isListed":true}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("POLL_SOURCE", "cached")
	if code := run([]string{"poll-boards", "--once"}); code != 0 {
		t.Fatalf("ashby cached poll returned %d", code)
	}
	var ashbyCount int
	if err = db.QueryRow(`SELECT count(*) FROM board_poll_snapshots s JOIN board_poll_runs r ON r.id=s.run_id JOIN ats_boards b ON b.id=r.board_id WHERE b.provider='ashby' AND NOT s.is_live_observation`).Scan(&ashbyCount); err != nil || ashbyCount != 1 {
		t.Fatalf("ashby snapshots=%d error=%v", ashbyCount, err)
	}

	if _, err = db.Exec(`UPDATE step_defaults SET mode='OFF' WHERE policy_version=1 AND step_key='poll_jobs'`); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`UPDATE board_poll_schedule SET next_due_at=now()`); err != nil {
		t.Fatal(err)
	}
	t.Setenv("POLL_SOURCE", "live")
	if code := run([]string{"poll-boards", "--once"}); code != 0 {
		t.Fatalf("live source OFF returned %d", code)
	}
	var lastMode, lastOutcome string
	if err = db.QueryRow(`SELECT step_mode,outcome FROM board_poll_runs ORDER BY id DESC LIMIT 1`).Scan(&lastMode, &lastOutcome); err != nil || lastMode != "OFF" || lastOutcome != "skipped" {
		t.Fatalf("live OFF mode=%s outcome=%s error=%v", lastMode, lastOutcome, err)
	}

}
