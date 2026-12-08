package monitor

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

func TestAlertCooldownAndRecovery(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	admin, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	schema := fmt.Sprintf("monitortest_%d", time.Now().UnixNano())
	if _, err = admin.Exec(`CREATE SCHEMA ` + schema); err != nil {
		t.Fatal(err)
	}
	defer admin.Exec(`DROP SCHEMA ` + schema + ` CASCADE`)
	uri, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	q := uri.Query()
	q.Set("search_path", schema)
	uri.RawQuery = q.Encode()
	db, err := sql.Open("pgx", uri.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	migration, err := os.ReadFile("../../migrations/000020_monitor_alerts.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(string(migration)); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	finding := Finding{Fingerprint: "test", Reason: "stale", Subject: "board", Owner: "operator", Action: "inspect", Runbook: "docs/CRON.md"}
	ctx := context.Background()
	for _, test := range []struct {
		at       time.Time
		findings []Finding
		want     int
	}{
		{now, []Finding{finding}, 1}, {now.Add(time.Minute), []Finding{finding}, 0}, {now.Add(time.Hour), []Finding{finding}, 1},
		{now.Add(61 * time.Minute), nil, 0}, {now.Add(62 * time.Minute), []Finding{finding}, 1},
	} {
		got, err := Persist(ctx, db, test.at, time.Hour, test.findings)
		if err != nil || len(got) != test.want {
			t.Fatalf("at %v: emitted=%d want=%d error=%v", test.at, len(got), test.want, err)
		}
	}
	if err := Drain(ctx, db, failingWriter{}); err == nil {
		t.Fatal("failed output accepted")
	}
	var pending int
	if err = db.QueryRow(`SELECT count(*) FROM monitor_alert_outbox WHERE sent_at IS NULL`).Scan(&pending); err != nil || pending != 3 {
		t.Fatalf("pending=%d error=%v", pending, err)
	}
	var output bytes.Buffer
	if err = Drain(ctx, db, &output); err != nil {
		t.Fatal(err)
	}
	if err = db.QueryRow(`SELECT count(*) FROM monitor_alert_outbox WHERE sent_at IS NULL`).Scan(&pending); err != nil || pending != 0 {
		t.Fatalf("remaining=%d error=%v", pending, err)
	}

}

func TestLoadIgnoresOfflineSnapshotsForFreshness(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	admin, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	schema := fmt.Sprintf("monitorload_%d", time.Now().UnixNano())
	if _, err = admin.Exec(`CREATE SCHEMA ` + schema); err != nil {
		t.Fatal(err)
	}
	defer admin.Exec(`DROP SCHEMA ` + schema + ` CASCADE`)
	uri, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	q := uri.Query()
	q.Set("search_path", schema)
	uri.RawQuery = q.Encode()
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
			t.Fatalf("%s: %v", file, err)
		}
	}
	statements := []string{
		`INSERT INTO policy_tiers(id,axis,name,enabled,version) VALUES('C','company','Company',true,1),('R','role','Role',true,1)`,
		`UPDATE policy_versions SET global_enabled=true WHERE version=1`,
		`UPDATE step_defaults SET mode='LIVE' WHERE policy_version=1 AND step_key='poll_jobs'`,
		`INSERT INTO companies(name,domain,company_tier_id) VALUES('Test','test.invalid','C')`,
		`INSERT INTO role_families(name,role_tier_id) VALUES('Engineer','R')`,
		`INSERT INTO ats_boards(company_id,provider,board_key,state) SELECT id,'greenhouse','test','verified' FROM companies`,
		`INSERT INTO source_policies(source,poll_allowed) VALUES('boards-api.greenhouse.io',true),('board:greenhouse:test',true)`,
		`INSERT INTO board_poll_schedule(board_id,next_due_at,scheduled_since) SELECT id,now()+interval '1 hour',now()-interval '3 hours' FROM ats_boards`,
		`INSERT INTO board_poll_runs(board_id,lease_token,started_at,finished_at,source_mode,step_mode,outcome,retry_class,trace_id,company_tier) SELECT id,'fixture',now(),now(),'cached','LIVE','success','none','trace','C' FROM ats_boards`,
		`INSERT INTO board_poll_snapshots(run_id,payload,content_sha256,captured_at,is_live_observation) SELECT id,convert_to('{"jobs":[]}','UTF8'),'hash',now(),false FROM board_poll_runs`,
	}
	for _, statement := range statements {
		if _, err = db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	_, boards, err := Load(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	if len(boards) != 1 || boards[0].LastLive != nil {
		t.Fatalf("offline affected freshness: %+v", boards)
	}
	foundStale := false
	for _, finding := range Evaluate(Config{Now: time.Now().UTC(), CronMaxAge: time.Hour, BoardMaxAge: 2 * time.Hour, FailureThreshold: 3}, nil, boards) {
		if finding.Reason == "stale_board" {
			foundStale = true
		}
	}
	if !foundStale {
		t.Fatal("cached replay hid a board that has never been observed live")
	}
	for i := 0; i < 5; i++ {
		var id int64
		at := time.Now().UTC().Add(time.Duration(i-5) * time.Minute)
		if err = db.QueryRow(`INSERT INTO board_poll_runs(board_id,lease_token,started_at,finished_at,source_mode,step_mode,outcome,retry_class,trace_id,company_tier) SELECT id,$1,$2,$2,'live','LIVE','success','none','trace','C' FROM ats_boards RETURNING id`, fmt.Sprintf("live%d", i), at).Scan(&id); err != nil {
			t.Fatal(err)
		}
		payload := `{"jobs":[{},{},{},{}]}`
		if i >= 3 {
			payload = `{"jobs":[{}]}`
		}
		if _, err = db.Exec(`INSERT INTO board_poll_snapshots(run_id,payload,content_sha256,captured_at,is_live_observation) VALUES($1,$2,'hash',$3,true)`, id, []byte(payload), at); err != nil {
			t.Fatal(err)
		}
	}
	_, boards, err = Load(context.Background(), db)
	if err != nil || len(boards) != 1 || !boards[0].CoverageDrop || boards[0].UnexpectedEmpty {
		t.Fatalf("coverage: %+v error=%v", boards, err)
	}
	if _, err = db.Exec(`UPDATE step_defaults SET mode='AUDIT' WHERE policy_version=1 AND step_key='poll_jobs'`); err != nil {
		t.Fatal(err)
	}
	_, boards, err = Load(context.Background(), db)
	if err != nil || len(boards) != 0 {
		t.Fatalf("audit-only boards=%+v error=%v", boards, err)
	}

}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("output unavailable") }
