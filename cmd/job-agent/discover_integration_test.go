package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"karun.tech/jobagent/internal/company"
)

// TestDiscoveryFixtureHelper executes the same command dispatcher in a child
// process, replacing only HTTP with a locally stored response map.
func TestDiscoveryFixtureHelper(t *testing.T) {
	path := os.Getenv("DISCOVERY_TEST_RESPONSES")
	if path == "" {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		os.Exit(3)
	}
	var fixtures map[string]struct {
		Status int    `json:"status"`
		Body   string `json:"body"`
	}
	if json.Unmarshal(data, &fixtures) != nil {
		os.Exit(3)
	}
	newDiscoveryInspector = func(db *sql.DB) *company.Inspector {
		return company.NewInspectorWithFetcher(db, func(ctx context.Context, target string, _ []string, authorize func(context.Context, string) error) (int, []byte, string, error) {
			u, err := url.Parse(target)
			if err != nil {
				return 0, nil, "", err
			}
			if err = authorize(ctx, u.Hostname()); err != nil {
				return 0, nil, "", err
			}
			fixture, ok := fixtures[u.Hostname()]
			if !ok {
				return 0, nil, "", errors.New("fixture unavailable")
			}
			return fixture.Status, []byte(fixture.Body), target, nil
		})
	}
	os.Exit(run([]string{"discover-companies", "--once"}))
}

func TestDiscoveryCommandFixtureModesAndFailure(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	admin, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	schema := fmt.Sprintf("discovery_fixture_%d", time.Now().UnixNano())
	if _, err = admin.Exec(`CREATE SCHEMA ` + schema); err != nil {
		t.Fatal(err)
	}
	defer admin.Exec(`DROP SCHEMA ` + schema + ` CASCADE`)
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
	for _, stmt := range []string{
		`UPDATE policy_versions SET global_enabled=true WHERE version=1`,
		`UPDATE step_defaults SET mode='LIVE' WHERE policy_version=1 AND step_key='discover_company'`,
		`INSERT INTO companies(name,domain) VALUES('Blocked','blocked.invalid'),('Healthy','healthy.invalid'),('Dynamic','dynamic.invalid'),('Denied','denied.invalid')`,
		`INSERT INTO company_seeds(company_id,url) SELECT id,'https://'||domain||'/careers' FROM companies ORDER BY id`,
		`INSERT INTO source_policies(source,discovery_allowed) VALUES('blocked.invalid',true),('healthy.invalid',true),('dynamic.invalid',true),('denied.invalid',false)`,
	} {
		if _, err = db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	fixturePath := filepath.Join(dir, "responses.json")
	fixtures := map[string]any{
		"blocked.invalid": map[string]any{"status": http.StatusForbidden, "body": ""},
		"healthy.invalid": map[string]any{"status": http.StatusOK, "body": `<a href="https://boards.greenhouse.io/example">Jobs</a>`},
		"dynamic.invalid": map[string]any{"status": http.StatusOK, "body": `<script src="/app.js"></script>`},
	}
	data, err := json.Marshal(fixtures)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(fixturePath, data, 0600); err != nil {
		t.Fatal(err)
	}
	invoke := func() int {
		t.Helper()
		cmd := exec.Command(os.Args[0], "-test.run=^TestDiscoveryFixtureHelper$")
		cmd.Env = append(os.Environ(), "DATABASE_URL="+u.String(), "DISCOVERY_TEST_RESPONSES="+fixturePath)
		out, err := cmd.CombinedOutput()
		if err == nil {
			return 0
		}
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			t.Fatalf("execute: %v %s", err, out)
		}
		return exit.ExitCode()
	}
	for i := 0; i < 2; i++ {
		if code := invoke(); code != 1 {
			t.Fatalf("LIVE status=%d", code)
		}
	}
	var boards, exceptions int
	if err = db.QueryRow(`SELECT count(*) FROM ats_boards`).Scan(&boards); err != nil {
		t.Fatal(err)
	}
	if err = db.QueryRow(`SELECT count(*) FROM browser_exceptions WHERE reason IN ('site_blocked','dynamic_review')`).Scan(&exceptions); err != nil {
		t.Fatal(err)
	}
	if boards != 1 || exceptions != 2 {
		t.Fatalf("boards=%d exceptions=%d", boards, exceptions)
	}
	if _, err = db.Exec(`UPDATE step_defaults SET mode='AUDIT' WHERE policy_version=1 AND step_key='discover_company'`); err != nil {
		t.Fatal(err)
	}
	if code := invoke(); code != 1 {
		t.Fatalf("AUDIT status=%d", code)
	}
	var previews int
	if err = db.QueryRow(`SELECT count(*) FROM audit_previews`).Scan(&previews); err != nil || previews != 3 {
		t.Fatalf("previews=%d error=%v", previews, err)
	}
	if _, err = db.Exec(`UPDATE step_defaults SET mode='OFF' WHERE policy_version=1 AND step_key='discover_company'`); err != nil {
		t.Fatal(err)
	}
	if code := invoke(); code != 0 {
		t.Fatalf("OFF status=%d", code)
	}
}

func TestProductionDiscoveryCommandDeniesNetwork(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	admin, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	schema := fmt.Sprintf("discovery_cli_%d", time.Now().UnixNano())
	if _, err = admin.Exec(`CREATE SCHEMA ` + schema); err != nil {
		t.Fatal(err)
	}
	defer admin.Exec(`DROP SCHEMA ` + schema + ` CASCADE`)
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
	for _, stmt := range []string{
		`UPDATE policy_versions SET global_enabled=true WHERE version=1`,
		`UPDATE step_defaults SET mode='LIVE' WHERE policy_version=1 AND step_key='discover_company'`,
		`INSERT INTO companies(name,domain) VALUES('Denied','denied.invalid')`,
		`INSERT INTO company_seeds(company_id,url) SELECT id,'https://denied.invalid/careers' FROM companies`,
		`INSERT INTO source_policies(source,discovery_allowed) VALUES('denied.invalid',false)`,
	} {
		if _, err = db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	t.Setenv("OPENAI_BASE_URL", "http://"+listener.Addr().String())
	t.Setenv("ANTHROPIC_BASE_URL", "http://"+listener.Addr().String())
	t.Setenv("DATABASE_URL", u.String())
	dir := t.TempDir()
	agent, wrapper := filepath.Join(dir, "job-agent"), filepath.Join(dir, "cron-wrapper")
	for _, build := range [][]string{{"build", "-o", agent, "."}, {"build", "-o", wrapper, "../cron-wrapper"}} {
		if out, err := exec.Command("go", build...).CombinedOutput(); err != nil {
			t.Fatalf("build %v: %v: %s", build, err, out)
		}
	}
	for i := 0; i < 2; i++ {
		command := exec.Command(wrapper, "-job", "discover-companies", "-log", filepath.Join(dir, "cron.jsonl"), "--", agent, "discover-companies", "--once")
		if out, err := command.CombinedOutput(); err != nil {
			t.Fatalf("discovery invocation: %v: %s", err, out)
		}
	}
	var cursor int64
	if err = db.QueryRow(`SELECT last_seed_id FROM discovery_schedule_cursor`).Scan(&cursor); err != nil || cursor != 1 {
		t.Fatalf("cursor=%d error=%v", cursor, err)
	}
	var runs int
	if err = db.QueryRow(`SELECT count(*) FROM cron_runs WHERE job_name='discover-companies' AND outcome='SUCCESS' AND finished_at IS NOT NULL`).Scan(&runs); err != nil || runs != 2 {
		t.Fatalf("successful runs=%d error=%v", runs, err)
	}
	if err = listener.(*net.TCPListener).SetDeadline(time.Now().Add(100 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	connection, err := listener.Accept()
	if connection != nil {
		connection.Close()
		t.Fatal("unexpected model endpoint connection")
	}
	var networkErr net.Error
	if !errors.As(err, &networkErr) || !networkErr.Timeout() {
		t.Fatalf("listener error=%v", err)
	}
}
