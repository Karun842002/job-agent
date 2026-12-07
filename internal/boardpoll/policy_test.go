package boardpoll

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"karun.tech/jobagent/internal/policy"
)

func TestBoardPolicyMixedRoleModes(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	db, err := sql.Open("pgx", dsn)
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
	if _, err := tx.ExecContext(ctx, `UPDATE policy_tiers SET enabled=false WHERE axis='role'`); err != nil {
		t.Fatal(err)
	}
	suffix := fmt.Sprint(time.Now().UnixNano())
	companyTier := "C" + suffix
	liveRole := "L" + suffix
	auditRole := "A" + suffix
	key := "board" + suffix
	for _, v := range []struct{ id, axis string }{{companyTier, "company"}, {liveRole, "role"}, {auditRole, "role"}} {
		if _, err = tx.ExecContext(ctx, `INSERT INTO policy_tiers(id,axis,name,enabled,version) VALUES($1,$2,$1,true,1)`, v.id, v.axis); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE policy_tiers SET settings='{"poll_interval":"1h"}' WHERE axis='company' AND id=$1`, companyTier); err != nil {
		t.Fatal(err)
	}
	var company, board, version int64
	if err = tx.QueryRowContext(ctx, `INSERT INTO companies(name,domain,company_tier_id) VALUES('test',$1,$2) RETURNING id`, suffix+".invalid", companyTier).Scan(&company); err != nil {
		t.Fatal(err)
	}
	if err = tx.QueryRowContext(ctx, `INSERT INTO ats_boards(company_id,provider,board_key) VALUES($1,'greenhouse',$2) RETURNING id`, company, key).Scan(&board); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO role_families(name,role_tier_id) VALUES('live',$1),('audit',$2)`, liveRole, auditRole); err != nil {
		t.Fatal(err)
	}
	if err = tx.QueryRowContext(ctx, `SELECT max(version) FROM policy_versions`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.ExecContext(ctx, `UPDATE policy_versions SET global_enabled=true WHERE version=$1`, version); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO step_defaults(policy_version,step_key,mode) VALUES($1,'poll_jobs','LIVE') ON CONFLICT(policy_version,step_key) DO UPDATE SET mode='LIVE'`, version); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO tier_step_modes(policy_version,axis,tier_id,step_key,mode) VALUES($1,'role',$2,'poll_jobs','AUDIT')`, version, auditRole); err != nil {
		t.Fatal(err)
	}
	for _, source := range []string{"boards-api.greenhouse.io", "board:greenhouse:" + key} {
		if _, err = tx.ExecContext(ctx, `INSERT INTO source_policies(source,poll_allowed) VALUES($1,true) ON CONFLICT(source) DO UPDATE SET poll_allowed=true`, source); err != nil {
			t.Fatal(err)
		}
	}
	lease := Lease{BoardID: board, Provider: "greenhouse", BoardKey: key}
	result, err := ResolveBoardPolicyTx(ctx, tx, lease)
	if err != nil || result.Mode != policy.Live || result.PollInterval != "1h" {
		t.Fatalf("live: %+v %v", result, err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE source_policies SET poll_allowed=false WHERE source=$1`, "board:greenhouse:"+key); err != nil {
		t.Fatal(err)
	}
	denied, err := ResolveBoardPolicyTx(ctx, tx, lease)
	if err != nil || denied.Mode != policy.Off {
		t.Fatalf("source denial: %+v %v", denied, err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE source_policies SET poll_allowed=true WHERE source=$1`, "board:greenhouse:"+key); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO tier_step_modes(policy_version,axis,tier_id,step_key,mode) VALUES($1,'role',$2,'poll_jobs','OFF')`, version, liveRole); err != nil {
		t.Fatal(err)
	}
	result, err = ResolveBoardPolicyTx(ctx, tx, lease)
	if err != nil || result.Mode != policy.Audit {
		t.Fatalf("audit: %+v %v", result, err)
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO tier_step_modes(policy_version,axis,tier_id,step_key,mode) VALUES($1,'company',$2,'poll_jobs','OFF')`, version, companyTier); err != nil {
		t.Fatal(err)
	}
	result, err = ResolveBoardPolicyTx(ctx, tx, lease)
	if err != nil || result.Mode != policy.Off {
		t.Fatalf("off: %+v %v", result, err)
	}
}
