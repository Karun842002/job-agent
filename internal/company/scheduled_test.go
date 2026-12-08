package company

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

func scheduledDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	admin, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("scheduled_%d", time.Now().UnixNano())
	if _, err = admin.Exec(`CREATE SCHEMA ` + schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = admin.Exec(`DROP SCHEMA ` + schema + ` CASCADE`); admin.Close() })
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := sql.Open("pgx", u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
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
	return db
}

type recordedInspector struct {
	ids    []int64
	fail   int64
	cancel context.CancelFunc
}

type blockingInspector struct{ started, release chan struct{} }

func (i blockingInspector) Discover(ctx context.Context, _ int64) ([]Candidate, error) {
	close(i.started)
	select {
	case <-i.release:
		return nil, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func TestScheduledPreventsConcurrentRuns(t *testing.T) {
	db := scheduledDB(t)
	if _, err := db.Exec(`INSERT INTO companies(name,domain) VALUES('Example','example.invalid')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO company_seeds(company_id,url) SELECT id,'https://example.invalid/' FROM companies`); err != nil {
		t.Fatal(err)
	}
	inspector := blockingInspector{started: make(chan struct{}), release: make(chan struct{})}
	result := make(chan error, 1)
	go func() { result <- DiscoverScheduled(context.Background(), db, inspector, 1) }()
	select {
	case <-inspector.started:
	case <-time.After(5 * time.Second):
		t.Fatal("first invocation did not start")
	}
	if err := DiscoverScheduled(context.Background(), db, &recordedInspector{}, 1); err == nil {
		t.Fatal("overlapping invocation succeeded")
	}
	close(inspector.release)
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	if err := DiscoverScheduled(context.Background(), db, &recordedInspector{}, 1); err != nil {
		t.Fatalf("lock not released: %v", err)
	}
}

func (i *recordedInspector) Discover(_ context.Context, id int64) ([]Candidate, error) {
	i.ids = append(i.ids, id)
	if i.cancel != nil {
		i.cancel()
	}
	if id == i.fail {
		return nil, errors.New("synthetic failure")
	}
	return nil, nil
}

func TestScheduledRotationFailureAndRestart(t *testing.T) {
	db := scheduledDB(t)
	if _, err := db.Exec(`INSERT INTO companies(name,domain) VALUES('Example','example.invalid')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO company_seeds(company_id,url) SELECT id,'https://example.invalid/'||n FROM companies CROSS JOIN generate_series(1,5) n`); err != nil {
		t.Fatal(err)
	}
	inspector := &recordedInspector{fail: 2}
	if err := DiscoverScheduled(context.Background(), db, inspector, 3); err == nil {
		t.Fatal("expected failed seed to fail invocation")
	}
	if !reflect.DeepEqual(inspector.ids, []int64{1, 2, 3}) {
		t.Fatalf("first page: %v", inspector.ids)
	}
	inspector.ids, inspector.fail = nil, 0
	if err := DiscoverScheduled(context.Background(), db, inspector, 3); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(inspector.ids, []int64{4, 5, 1}) {
		t.Fatalf("rotated page: %v", inspector.ids)
	}
	ctx, cancel := context.WithCancel(context.Background())
	inspector.ids, inspector.cancel = nil, cancel
	if err := DiscoverScheduled(ctx, db, inspector, 3); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	inspector.ids, inspector.cancel = nil, nil
	if err := DiscoverScheduled(context.Background(), db, inspector, 1); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(inspector.ids, []int64{2}) {
		t.Fatalf("resume: %v", inspector.ids)
	}
}

func TestScheduledRealInspectorPolicyAndReplay(t *testing.T) {
	db := scheduledDB(t)
	ctx := context.Background()
	setup := []string{
		`UPDATE policy_versions SET global_enabled=true WHERE version=1`,
		`UPDATE step_defaults SET mode='LIVE' WHERE policy_version=1 AND step_key='discover_company'`,
		`INSERT INTO companies(name,domain) VALUES('Allowed','allowed.invalid'),('Denied','denied.invalid'),('Dynamic','dynamic.invalid')`,
		`INSERT INTO company_seeds(company_id,url) SELECT id,'https://'||domain||'/careers' FROM companies ORDER BY id`,
		`INSERT INTO source_policies(source,discovery_allowed) VALUES('allowed.invalid',true),('denied.invalid',false),('dynamic.invalid',true)`,
	}
	for _, statement := range setup {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	inspector := NewInspector(db)
	var requests []string
	inspector.fetch = func(ctx context.Context, target string, hosts []string, authorize func(context.Context, string) error) (int, []byte, string, error) {
		u, _ := url.Parse(target)
		if err := authorize(ctx, u.Hostname()); err != nil {
			return 0, nil, "", err
		}
		requests = append(requests, u.Hostname())
		body := `<a href="https://boards.greenhouse.io/allowed">Jobs</a>`
		if u.Hostname() == "dynamic.invalid" {
			body = `<script src="/app.js"></script>`
		}
		return http.StatusOK, []byte(body), target, nil
	}
	for n := 0; n < 2; n++ {
		if err := DiscoverScheduled(ctx, db, inspector, 100); err != nil {
			t.Fatal(err)
		}
	}
	if !reflect.DeepEqual(requests, []string{"allowed.invalid", "dynamic.invalid", "allowed.invalid", "dynamic.invalid"}) {
		t.Fatalf("requests: %v", requests)
	}
	var boards, exceptions int
	if err := db.QueryRow(`SELECT count(*) FROM ats_boards`).Scan(&boards); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT count(*) FROM browser_exceptions WHERE reason='dynamic_review'`).Scan(&exceptions); err != nil {
		t.Fatal(err)
	}
	if boards != 1 || exceptions != 1 {
		t.Fatalf("boards=%d exceptions=%d", boards, exceptions)
	}
	if _, err := db.Exec(`UPDATE step_defaults SET mode='AUDIT' WHERE policy_version=1 AND step_key='discover_company'`); err != nil {
		t.Fatal(err)
	}
	if err := DiscoverScheduled(ctx, db, inspector, 100); err != nil {
		t.Fatal(err)
	}
	var previews int
	if err := db.QueryRow(`SELECT count(*) FROM audit_previews`).Scan(&previews); err != nil || previews != 2 {
		t.Fatalf("audit previews=%d error=%v", previews, err)
	}
	if err := db.QueryRow(`SELECT count(*) FROM ats_boards`).Scan(&boards); err != nil || boards != 1 {
		t.Fatalf("audit modified boards=%d error=%v", boards, err)
	}
	if _, err := db.Exec(`UPDATE step_defaults SET mode='OFF' WHERE policy_version=1 AND step_key='discover_company'`); err != nil {
		t.Fatal(err)
	}
	if err := DiscoverScheduled(ctx, db, inspector, 100); err != nil {
		t.Fatal(err)
	}
	if len(requests) != 6 {
		t.Fatalf("OFF fetched: %v", requests)
	}
}
