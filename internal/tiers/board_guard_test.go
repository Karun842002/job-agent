package tiers

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"karun.tech/jobagent/internal/policy"
)

func TestBoardIntakeGuardIntegration(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	db, err := sql.Open("pgx", url)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	version := time.Now().UnixNano()
	key := fmt.Sprintf("guard-%d", version)
	host := "boards-api.greenhouse.io"
	scope := "board:greenhouse:" + key
	var company, board int64
	if err := tx.QueryRowContext(ctx, "INSERT INTO companies(name,domain) VALUES('guard fixture',$1) RETURNING id", key+".example").Scan(&company); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRowContext(ctx, "INSERT INTO ats_boards(company_id,provider,board_key) VALUES($1,'greenhouse',$2) RETURNING id", company, key).Scan(&board); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO policy_versions(version,global_enabled) VALUES($1,true)", version); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO step_defaults(policy_version,step_key,mode) VALUES($1,'validate_board','LIVE')", version); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO source_policies(source,discovery_allowed) VALUES($1,true) ON CONFLICT (source) DO UPDATE SET discovery_allowed=true", host); err != nil {
		t.Fatal(err)
	}
	in := ProposalInput{BoardID: board, CompanyID: company, SourceURL: "https://" + host + "/v1/boards/" + key + "/jobs"}
	if err := checkBoardIntakeTx(ctx, tx, in, host); !errors.Is(err, policy.ErrSourceUnregistered) {
		t.Fatalf("missing board permission: %v", err)
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO source_policies(source,discovery_allowed) VALUES($1,true)", scope); err != nil {
		t.Fatal(err)
	}
	if err := checkBoardIntakeTx(ctx, tx, in, "api.ashbyhq.com"); err == nil {
		t.Fatal("provider mismatch allowed")
	}
	wrongBoard := in
	wrongBoard.SourceURL = "https://" + host + "/v1/boards/another/jobs"
	if err := checkBoardIntakeTx(ctx, tx, wrongBoard, host); err == nil {
		t.Fatal("different board identity allowed")
	}
	if err := checkBoardIntakeTx(ctx, tx, in, host); err != nil {
		t.Fatalf("permitted board: %v", err)
	}
	for _, mode := range []string{"OFF", "AUDIT"} {
		if _, err := tx.ExecContext(ctx, "UPDATE step_defaults SET mode=$1 WHERE policy_version=$2 AND step_key='validate_board'", mode, version); err != nil {
			t.Fatal(err)
		}
		if err := checkBoardIntakeTx(ctx, tx, in, host); !errors.Is(err, policy.ErrIntakeDenied) {
			t.Fatalf("%s mode allowed: %v", mode, err)
		}
	}
}
