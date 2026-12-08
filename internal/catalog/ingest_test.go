package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

func TestIngestReplayAndClosure(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	admin, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	schema := fmt.Sprintf("catalogtest_%d", time.Now().UnixNano())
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
	var board int64
	if err = db.QueryRow(`INSERT INTO companies(name,domain) VALUES('test','test.invalid') RETURNING id`).Scan(new(int64)); err != nil {
		t.Fatal(err)
	}
	if err = db.QueryRow(`INSERT INTO ats_boards(company_id,provider,board_key) SELECT id,'greenhouse','test' FROM companies LIMIT 1 RETURNING id`).Scan(&board); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO policy_tiers(id,axis,name,enabled,version) VALUES('C','company','Company',true,1),('R','role','Role',true,1)`); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`UPDATE companies SET company_tier_id='C'`); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO role_families(name,role_tier_id) VALUES('Engineer','R')`); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`UPDATE policy_versions SET global_enabled=true WHERE version=1`); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`UPDATE step_defaults SET mode='LIVE' WHERE policy_version=1 AND step_key IN ('poll_jobs','normalise_jobs')`); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO source_policies(source,poll_allowed) VALUES('boards-api.greenhouse.io',true),('board:greenhouse:test',true)`); err != nil {
		t.Fatal(err)
	}
	policyTx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	allowed, err := JobPolicy(board)(context.Background(), policyTx, Job{Title: "Engineer"})
	if err != nil || !allowed {
		policyTx.Rollback()
		t.Fatalf("allowed=%t error=%v", allowed, err)
	}
	allowed, err = JobPolicy(board)(context.Background(), policyTx, Job{Title: "Unknown"})
	if err != nil || allowed {
		policyTx.Rollback()
		t.Fatalf("unknown allowed=%t error=%v", allowed, err)
	}
	if _, err = policyTx.Exec(`INSERT INTO tier_step_modes(policy_version,axis,tier_id,step_key,mode) VALUES(1,'role','R','poll_jobs','OFF')`); err != nil {
		t.Fatal(err)
	}
	allowed, err = JobPolicy(board)(context.Background(), policyTx, Job{Title: "Engineer"})
	if err != nil || allowed {
		policyTx.Rollback()
		t.Fatalf("poll-off role allowed=%t error=%v", allowed, err)
	}
	policyTx.Rollback()
	base := time.Now().UTC().Add(-24 * time.Hour).Truncate(time.Second)
	insert := func(seq int, body string, live bool) int64 {
		t.Helper()
		var id int64
		at := base.Add(time.Duration(seq) * time.Hour)
		err := db.QueryRow(`INSERT INTO board_poll_runs(board_id,lease_token,started_at,finished_at,source_mode,step_mode,outcome,retry_class,trace_id,company_tier) VALUES($1,$2,$3,$3,$4,'LIVE','success','none','trace','T1') RETURNING id`, board, fmt.Sprint(seq), at, map[bool]string{true: "live", false: "cached"}[live]).Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec(`INSERT INTO board_poll_snapshots(run_id,payload,content_sha256,captured_at,is_live_observation) VALUES($1,$2,'hash',$3,$4)`, id, []byte(body), at, live); err != nil {
			t.Fatal(err)
		}
		return id
	}
	ctx := context.Background()
	allow := func(context.Context, *sql.Tx, Job) (bool, error) { return true, nil }
	first := insert(1, `{"jobs":[{"id":1,"title":"Engineer","location":{"name":"London"},"content":"First"}]}`, true)
	var wg sync.WaitGroup
	concurrent := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			concurrent <- Ingest(ctx, db, first, time.Hour, func(context.Context, *sql.Tx) error { return nil }, allow)
		}()
	}
	wg.Wait()
	close(concurrent)
	for err := range concurrent {
		if err != nil {
			t.Fatal(err)
		}
	}
	second := insert(2, `{"jobs":[{"id":1,"title":"Engineer","location":{"name":"London"},"content":"Second"}]}`, true)
	fail := func(context.Context, *sql.Tx, Job) (bool, error) { return false, errors.New("interrupted") }
	if err = Ingest(ctx, db, second, time.Hour, func(context.Context, *sql.Tx) error { return nil }, fail); err == nil {
		t.Fatal("failed ingestion succeeded")
	}
	var before int
	if err = db.QueryRow(`SELECT count(*) FROM job_versions`).Scan(&before); err != nil || before != 1 {
		t.Fatalf("rollback versions=%d error=%v", before, err)
	}
	if err = Ingest(ctx, db, second, time.Hour, func(context.Context, *sql.Tx) error { return nil }, allow); err != nil {
		t.Fatal(err)
	}
	var versions int
	if err = db.QueryRow(`SELECT count(*) FROM job_versions`).Scan(&versions); err != nil || versions != 2 {
		t.Fatalf("versions=%d err=%v", versions, err)
	}
	offline := insert(3, `{"jobs":[{"id":1,"title":"Old fixture","content":"Historical"}]}`, false)
	if err = Ingest(ctx, db, offline, time.Hour, func(context.Context, *sql.Tx) error { return nil }, allow); err != nil {
		t.Fatal(err)
	}
	var liveTitle string
	if err = db.QueryRow(`SELECT title FROM jobs WHERE source_class='live'`).Scan(&liveTitle); err != nil || liveTitle != "Engineer" {
		t.Fatalf("live title=%q error=%v", liveTitle, err)
	}
	denied := insert(4, `{"jobs":[{"id":2,"title":"Restricted"}]}`, false)
	deny := func(context.Context, *sql.Tx, Job) (bool, error) { return false, nil }
	if err = Ingest(ctx, db, denied, time.Hour, func(context.Context, *sql.Tx) error { return nil }, deny); !errors.Is(err, ErrPendingPolicy) {
		t.Fatalf("expected pending policy, got %v", err)
	}
	var attempts int
	if err = db.QueryRow(`SELECT count(*) FROM catalog_pending_attempts WHERE run_id=$1`, denied).Scan(&attempts); err != nil || attempts != 1 {
		t.Fatalf("pending attempts=%d error=%v", attempts, err)
	}
	var count int
	if err = db.QueryRow(`SELECT count(*) FROM jobs`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("denied job count=%d error=%v", count, err)
	}
	cached := insert(5, `{"jobs":[]}`, false)
	if err = Ingest(ctx, db, cached, time.Hour, func(context.Context, *sql.Tx) error { return nil }, allow); err != nil {
		t.Fatal(err)
	}
	third := insert(6, `{"jobs":[]}`, true)
	if err = Ingest(ctx, db, third, time.Hour, func(context.Context, *sql.Tx) error { return nil }, allow); err != nil {
		t.Fatal(err)
	}
	var state string
	if err = db.QueryRow(`SELECT state FROM jobs WHERE source_class='live'`).Scan(&state); err != nil || state != "open" {
		t.Fatalf("first absence state=%s err=%v", state, err)
	}
	fourth := insert(7, `{"jobs":[]}`, true)
	if err = Ingest(ctx, db, fourth, time.Hour, func(context.Context, *sql.Tx) error { return nil }, allow); err != nil {
		t.Fatal(err)
	}
	if err = db.QueryRow(`SELECT state FROM jobs WHERE source_class='live'`).Scan(&state); err != nil || state != "closed" {
		t.Fatalf("second absence state=%s err=%v", state, err)
	}
	lateCached := insert(20, `{"jobs":[]}`, false)
	if err = Ingest(ctx, db, lateCached, time.Hour, func(context.Context, *sql.Tx) error { return nil }, allow); err != nil {
		t.Fatal(err)
	}
	if err = db.QueryRow(`INSERT INTO ats_boards(company_id,provider,board_key) SELECT id,'greenhouse','second' FROM companies LIMIT 1 RETURNING id`).Scan(&board); err != nil {
		t.Fatal(err)
	}
	duplicate := insert(8, `{"jobs":[{"id":2,"title":"Engineer","location":{"name":"London"},"content":"Other"}]}`, true)
	if err = Ingest(ctx, db, duplicate, time.Hour, func(context.Context, *sql.Tx) error { return nil }, allow); err != nil {
		t.Fatal(err)
	}
	var jobs, candidates int
	if err = db.QueryRow(`SELECT count(*) FROM jobs`).Scan(&jobs); err != nil {
		t.Fatal(err)
	}
	if err = db.QueryRow(`SELECT count(*) FROM duplicate_candidates`).Scan(&candidates); err != nil {
		t.Fatal(err)
	}
	if jobs != 3 || candidates != 1 {
		t.Fatalf("jobs=%d duplicate candidates=%d", jobs, candidates)
	}
	var a, b int64
	if err = db.QueryRow(`SELECT job_a,job_b FROM duplicate_candidates`).Scan(&a, &b); err != nil {
		t.Fatal(err)
	}
	review := http.NewServeMux()
	RegisterDuplicates(review, db)
	pending := httptest.NewRecorder()
	review.ServeHTTP(pending, httptest.NewRequest(http.MethodGet, "/api/v1/job-duplicates", nil))
	var matches []duplicateCandidate
	if err = json.Unmarshal(pending.Body.Bytes(), &matches); err != nil || len(matches) != 1 {
		t.Fatalf("pending=%d error=%v", len(matches), err)
	}
	dismiss := httptest.NewRecorder()
	review.ServeHTTP(dismiss, httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/v1/job-duplicates/%d/%d/dismiss", a, b), nil))
	if dismiss.Code != http.StatusNoContent {
		t.Fatalf("dismiss status=%d body=%s", dismiss.Code, dismiss.Body.String())
	}
	var events int
	if err = db.QueryRow(`SELECT count(*) FROM audit_events WHERE event_name='duplicate_dismissed'`).Scan(&events); err != nil || events != 1 {
		t.Fatalf("audit events=%d error=%v", events, err)
	}
	var retainedJobs, retainedSources, retainedVersions int
	if err = db.QueryRow(`SELECT count(*) FROM jobs WHERE id IN ($1,$2)`, a, b).Scan(&retainedJobs); err != nil {
		t.Fatal(err)
	}
	if err = db.QueryRow(`SELECT count(*) FROM source_jobs WHERE job_id IN ($1,$2)`, a, b).Scan(&retainedSources); err != nil {
		t.Fatal(err)
	}
	if err = db.QueryRow(`SELECT count(*) FROM job_versions WHERE job_id IN ($1,$2)`, a, b).Scan(&retainedVersions); err != nil {
		t.Fatal(err)
	}
	if retainedJobs != 2 || retainedSources != 2 || retainedVersions < 2 {
		t.Fatalf("dismissal changed history: jobs=%d sources=%d versions=%d", retainedJobs, retainedSources, retainedVersions)
	}
	merge := httptest.NewRecorder()
	review.ServeHTTP(merge, httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/v1/job-duplicates/%d/%d/merge", a, b), nil))
	if merge.Code != http.StatusNotFound {
		t.Fatalf("unexpected merge endpoint status=%d", merge.Code)
	}

	mux := http.NewServeMux()
	Register(mux, db)
	RegisterDetails(mux, db)
	RegisterDashboard(mux, db)
	RegisterDuplicates(mux, db)
	dashboard := httptest.NewRecorder()
	mux.ServeHTTP(dashboard, httptest.NewRequest(http.MethodGet, "/api/v1/dashboard", nil))
	if dashboard.Code != 200 || !strings.Contains(dashboard.Body.String(), "Board coverage") || !strings.Contains(dashboard.Body.String(), "greenhouse") || !strings.Contains(dashboard.Body.String(), base.Add(7*time.Hour).Format("2006-01-02 15:04")) {
		t.Fatalf("dashboard status=%d body=%s", dashboard.Code, dashboard.Body.String())
	}
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/jobs?q=engineer&source_class=live", nil))
	var results []searchJob
	if err := json.Unmarshal(recorder.Body.Bytes(), &results); err != nil || recorder.Code != 200 || len(results) != 2 {
		t.Fatalf("search status=%d results=%d error=%v", recorder.Code, len(results), err)
	}
	detail := httptest.NewRecorder()
	mux.ServeHTTP(detail, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/v1/jobs/%d", results[0].ID), nil))
	var response struct {
		Versions []jobVersion `json:"versions"`
	}
	if err := json.Unmarshal(detail.Body.Bytes(), &response); err != nil || detail.Code != 200 || len(response.Versions) != 2 {
		t.Fatalf("detail status=%d versions=%d error=%v", detail.Code, len(response.Versions), err)
	}

	pendingA := insert(9, `{"jobs":[]}`, true)
	pendingB := insert(10, `{"jobs":[]}`, true)
	if err = IngestPending(ctx, db, time.Hour, 1); err != nil {
		t.Fatal(err)
	}
	if err = IngestPending(ctx, db, time.Hour, 1); err != nil {
		t.Fatal(err)
	}
	var rotated int
	if err = db.QueryRow(`SELECT count(*) FROM catalog_pending_attempts WHERE run_id IN ($1,$2)`, pendingA, pendingB).Scan(&rotated); err != nil || rotated != 2 {
		t.Fatalf("queue attempts=%d error=%v", rotated, err)
	}

}
