package main

import (
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

func TestDiscoveryMonitorCommand(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	admin, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	schema := fmt.Sprintf("monitorcli_%d", time.Now().UnixNano())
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
	t.Setenv("DATABASE_URL", uri.String())
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	t.Setenv("OPENAI_BASE_URL", "http://"+listener.Addr().String())
	t.Setenv("ANTHROPIC_BASE_URL", "http://"+listener.Addr().String())
	if code := run([]string{"discovery-monitor", "--once"}); code != 0 {
		t.Fatalf("monitor exited %d", code)
	}
	var count int
	var latest time.Time
	if err = db.QueryRow(`SELECT count(*),max(last_emitted_at) FROM monitor_alerts WHERE active`).Scan(&count, &latest); err != nil || count != 2 {
		t.Fatalf("count=%d error=%v", count, err)
	}
	if code := run([]string{"discovery-monitor", "--once"}); code != 0 {
		t.Fatalf("second monitor exited %d", code)
	}
	if err := listener.(*net.TCPListener).SetDeadline(time.Now().Add(100 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	conn, acceptErr := listener.Accept()
	if conn != nil {
		conn.Close()
	}
	var netErr net.Error
	if !errors.As(acceptErr, &netErr) || !netErr.Timeout() {
		t.Fatalf("unexpected model-provider connection: %v", acceptErr)
	}
	var second time.Time
	if err = db.QueryRow(`SELECT max(last_emitted_at) FROM monitor_alerts WHERE active`).Scan(&second); err != nil || !second.Equal(latest) {
		t.Fatalf("cooldown changed %v to %v: %v", latest, second, err)
	}
}
