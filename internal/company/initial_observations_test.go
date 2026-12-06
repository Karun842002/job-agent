package company

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"karun.tech/jobagent/internal/policy"
)

func TestInitialBoardRelevanceOfflineIntegration(t *testing.T) {
	for _, provider := range []string{"greenhouse", "ashby"} {
		t.Run(provider, func(t *testing.T) { testInitialBoardRelevance(t, provider) })
	}
}

func testInitialBoardRelevance(t *testing.T, provider string) {
	t.Helper()
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	db, err := sql.Open("pgx", databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	version := time.Now().UnixNano()
	suffix := fmt.Sprint(version)
	if _, err := db.ExecContext(ctx, "INSERT INTO policy_versions(version,global_enabled) VALUES($1,true)", version); err != nil {
		t.Fatal(err)
	}
	for _, step := range []string{"discover_company", "validate_board", "tier_proposal"} {
		if _, err := db.ExecContext(ctx, "INSERT INTO step_defaults(policy_version,step_key,mode) VALUES($1,$2,'LIVE')", version, step); err != nil {
			t.Fatal(err)
		}
	}
	store := Store{DB: db}
	company, err := store.CreateCompany(ctx, Company{Name: "initial capture fixture", Domain: "initial-" + suffix + ".example"})
	if err != nil {
		t.Fatal(err)
	}
	host := "boards-api.greenhouse.io"
	if provider == "ashby" {
		host = "api.ashbyhq.com"
	}
	key := "fixture-" + suffix
	scope := "board:" + provider + ":" + key
	careersHost := "careers-" + suffix + ".example"
	t.Cleanup(func() {
		cleanup, err := sql.Open("pgx", databaseURL)
		if err != nil {
			t.Error(err)
			return
		}
		defer cleanup.Close()
		for _, item := range []struct {
			query string
			arg   any
		}{
			{"DELETE FROM tier_proposals WHERE company_id=$1", company.ID},
			{"DELETE FROM ats_boards WHERE company_id=$1", company.ID},
			{"DELETE FROM company_seeds WHERE company_id=$1", company.ID},
			{"DELETE FROM companies WHERE id=$1", company.ID},
			{"DELETE FROM career_evidence WHERE source_ref=$1", suffix},
			{"DELETE FROM source_reliability WHERE source=$1", host},
			{"DELETE FROM source_policies WHERE source=$1", host},
			{"DELETE FROM source_policies WHERE source=$1", scope},
			{"DELETE FROM source_policies WHERE source=$1", careersHost},
		} {
			if _, err := cleanup.ExecContext(context.Background(), item.query, item.arg); err != nil {
				t.Error(err)
			}
		}
	})
	for _, source := range []string{host, scope, careersHost} {
		if _, err := db.ExecContext(ctx, "INSERT INTO source_policies(source,discovery_allowed) VALUES($1,true)", source); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO source_reliability(source,reliable,evidence_ref,reviewed_at) VALUES($1,true,'fixture',now())", host); err != nil {
		t.Fatal(err)
	}
	seed, err := store.CreateSeed(ctx, Seed{CompanyID: company.ID, URL: "https://" + careersHost + "/careers"})
	if err != nil {
		t.Fatal(err)
	}
	boardHost := "boards.greenhouse.io"
	if provider == "ashby" {
		boardHost = "jobs.ashbyhq.com"
	}
	inspector := NewInspector(db)
	inspector.fetch = func(ctx context.Context, target string, hosts []string, authorize func(context.Context, string) error) (int, []byte, string, error) {
		if err := authorize(ctx, careersHost); err != nil {
			return 0, nil, "", err
		}
		return 200, []byte(`<a href="https://` + boardHost + `/` + key + `">Jobs</a>`), target, nil
	}
	if found, err := inspector.Discover(ctx, seed.ID); err != nil || len(found) != 1 {
		t.Fatalf("discover board: %v", err)
	}
	var boardID int64
	if err := db.QueryRowContext(ctx, "SELECT id FROM ats_boards WHERE company_id=$1 AND provider=$2 AND board_key=$3", company.ID, provider, key).Scan(&boardID); err != nil {
		t.Fatal(err)
	}
	board, err := store.GetBoard(ctx, boardID)
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.ReadFile(filepath.Join("..", "..", "testdata", "board_snapshots", provider+"-descriptions.json"))
	if err != nil {
		t.Fatal(err)
	}
	var snapshot struct {
		Jobs []struct {
			Title       string `json:"title"`
			Location    string `json:"location"`
			Description string `json:"description"`
		} `json:"jobs"`
	}
	if err := json.Unmarshal(file, &snapshot); err != nil || len(snapshot.Jobs) < 3 {
		t.Fatalf("fixture: %v", err)
	}
	// The candidate facts are synthetic; the job title and location come from the saved provider snapshot.
	index, skill := 1, "Salesforce"
	if provider == "ashby" {
		index, skill = 2, "Python"
	}
	job := snapshot.Jobs[index]
	for i, fact := range []struct{ kind, value string }{{"experience", "synthetic experience"}, {"preferred_location", job.Location}, {"target_title", "synthetic unrelated title"}, {"skill", skill}} {
		if _, err := db.ExecContext(ctx, `INSERT INTO career_evidence(fact_key,kind,value,source_ref,version,verified) VALUES($1,$2,$3,$4,1,true)`, fmt.Sprintf("%s-%d", suffix, i), fact.kind, fact.value, suffix); err != nil {
			t.Fatal(err)
		}
	}
	jobs := []map[string]any{{"title": job.Title, "location": map[string]string{"name": job.Location}, "content": job.Description}}
	if provider == "ashby" {
		jobs = []map[string]any{{"title": job.Title, "location": job.Location, "isListed": true, "descriptionPlain": job.Description}}
	}
	listing, _ := json.Marshal(map[string]any{"jobs": jobs})
	validator := NewValidator(db)
	var reads atomic.Int64
	var mutateBoard atomic.Bool
	var flipProposal atomic.Bool
	validator.fetch = func(ctx context.Context, target string, hosts []string, authorize func(context.Context, string) error) (int, []byte, error) {
		if err := authorize(ctx, host); err != nil {
			return 0, nil, err
		}
		if provider == "ashby" {
			return 200, listing, nil
		}
		if target == "https://"+host+"/v1/boards/"+key+"/jobs?content=true" {
			reads.Add(1)
			if flipProposal.Load() {
				if _, err := db.ExecContext(ctx, "UPDATE step_defaults SET mode='OFF' WHERE policy_version=$1 AND step_key='tier_proposal'", version); err != nil {
					return 0, nil, err
				}
			}
			if mutateBoard.Load() {
				if _, err := db.ExecContext(ctx, "UPDATE ats_boards SET board_key=$1 WHERE id=$2", key+"-changed", board.ID); err != nil {
					return 0, nil, err
				}
			}
			return 200, listing, nil
		}
		return 200, []byte(`{"name":"fixture"}`), nil
	}
	if _, err := db.ExecContext(ctx, "UPDATE step_defaults SET mode='OFF' WHERE policy_version=$1 AND step_key='tier_proposal'", version); err != nil {
		t.Fatal(err)
	}
	if _, err := validator.Validate(ctx, board.ID); err != nil {
		t.Fatal(err)
	}
	if reads.Load() != 0 {
		t.Fatal("OFF proposal mode fetched listings")
	}
	if provider == "greenhouse" {
		if _, err := db.ExecContext(ctx, "UPDATE step_defaults SET mode='LIVE' WHERE policy_version=$1 AND step_key='tier_proposal'", version); err != nil {
			t.Fatal(err)
		}
		flipProposal.Store(true)
		if _, err := validator.Validate(ctx, board.ID); !errors.Is(err, policy.ErrPolicyChanged) {
			t.Fatalf("policy change during capture: %v", err)
		}
		flipProposal.Store(false)
		if _, err := db.ExecContext(ctx, "UPDATE step_defaults SET mode='LIVE' WHERE policy_version=$1 AND step_key='tier_proposal'", version); err != nil {
			t.Fatal(err)
		}
		mutateBoard.Store(true)
		if _, err := validator.Validate(ctx, board.ID); err == nil || !strings.Contains(err.Error(), "board changed during initial read") {
			t.Fatalf("changed board accepted: %v", err)
		}
		mutateBoard.Store(false)
		if _, err := db.ExecContext(ctx, "UPDATE ats_boards SET board_key=$1 WHERE id=$2", key, board.ID); err != nil {
			t.Fatal(err)
		}
		var count int
		if err := db.QueryRowContext(ctx, "SELECT count(*) FROM initial_board_observations WHERE board_id=$1", board.ID).Scan(&count); err != nil || count != 0 {
			t.Fatalf("changed board cached: %d %v", count, err)
		}
	}
	if _, err := db.ExecContext(ctx, "UPDATE step_defaults SET mode='AUDIT' WHERE policy_version=$1 AND step_key='tier_proposal'", version); err != nil {
		t.Fatal(err)
	}
	if _, err := validator.Validate(ctx, board.ID); err != nil {
		t.Fatal(err)
	}
	var auditCaches, auditProposals, auditPreviews int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM initial_board_observations WHERE board_id=$1", board.ID).Scan(&auditCaches); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM tier_proposals WHERE company_id=$1", company.ID).Scan(&auditProposals); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM audit_previews WHERE step_run_id=$1", fmt.Sprintf("proposal:%d", company.ID)).Scan(&auditPreviews); err != nil {
		t.Fatal(err)
	}
	if auditCaches != 0 || auditProposals != 0 || auditPreviews == 0 {
		t.Fatalf("AUDIT caches=%d proposals=%d previews=%d", auditCaches, auditProposals, auditPreviews)
	}
	if _, err := db.ExecContext(ctx, "UPDATE step_defaults SET mode='LIVE' WHERE policy_version=$1 AND step_key='tier_proposal'", version); err != nil {
		t.Fatal(err)
	}
	// Capture once with the latest skill unverified; a later verified version
	// must match the stored public-text fingerprints without another board read.
	if _, err := db.ExecContext(ctx, `INSERT INTO career_evidence(fact_key,kind,value,source_ref,version,verified) VALUES($1,'skill',$2,$3,2,false)`, suffix+"-3", skill, suffix); err != nil {
		t.Fatal(err)
	}
	if _, err := validator.Validate(ctx, board.ID); err != nil {
		t.Fatal(err)
	}
	var before int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM tier_proposals WHERE company_id=$1", company.ID).Scan(&before); err != nil || before != 0 {
		t.Fatalf("unverified skill created proposals: %d %v", before, err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO career_evidence(fact_key,kind,value,source_ref,version,verified) VALUES($1,'skill',$2,$3,3,true)`, suffix+"-3", skill, suffix); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := inspector.Discover(ctx, seed.ID); err != nil {
				errs <- err
				return
			}
			_, err := validator.Validate(ctx, board.ID)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if provider == "greenhouse" && reads.Load() != 4 {
		t.Fatalf("listing reads=%d want one policy-change, one changed-board, one AUDIT and one LIVE read", reads.Load())
	}
	var companyCount, roleCount, captures int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM tier_proposals WHERE company_id=$1 AND role_family_id IS NULL", company.ID).Scan(&companyCount); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM tier_proposals WHERE company_id=$1 AND role_family_id IS NOT NULL", company.ID).Scan(&roleCount); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM initial_board_observations WHERE board_id=$1", board.ID).Scan(&captures); err != nil {
		t.Fatal(err)
	}
	if companyCount != 1 || roleCount != 1 || captures != 1 {
		t.Fatalf("company=%d role=%d captures=%d", companyCount, roleCount, captures)
	}
	var saved string
	if err := db.QueryRowContext(ctx, "SELECT observations::text FROM initial_board_observations WHERE board_id=$1", board.ID).Scan(&saved); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(saved, job.Description) || strings.Contains(strings.ToLower(saved), strings.ToLower(skill)) {
		t.Fatal("cached observation contains raw posting content or candidate skill")
	}
	if _, err := db.ExecContext(ctx, "UPDATE initial_board_observations SET skill_index_version=0 WHERE board_id=$1", board.ID); err != nil {
		t.Fatal(err)
	}
	beforeReads := reads.Load()
	if _, err := validator.Validate(ctx, board.ID); err == nil || !strings.Contains(err.Error(), "lacks the current skill index") {
		t.Fatalf("stale skill index accepted: %v", err)
	}
	if reads.Load() != beforeReads {
		t.Fatal("stale cache triggered an extra listing fetch beyond board validation")
	}
	if _, err := db.ExecContext(ctx, "UPDATE initial_board_observations SET skill_index_version=1 WHERE board_id=$1", board.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "UPDATE source_policies SET discovery_allowed=false WHERE source=$1", scope); err != nil {
		t.Fatal(err)
	}
	if _, err := validator.Validate(ctx, board.ID); !errors.Is(err, policy.ErrCapabilityDenied) {
		t.Fatalf("revoked board permission: %v", err)
	}
	if _, err := db.ExecContext(ctx, "UPDATE source_policies SET discovery_allowed=true WHERE source=$1", scope); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "UPDATE step_defaults SET mode='AUDIT' WHERE policy_version=$1 AND step_key='tier_proposal'", version); err != nil {
		t.Fatal(err)
	}
	if _, err := validator.Validate(ctx, board.ID); err != nil {
		t.Fatal(err)
	}
	var after int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM tier_proposals WHERE company_id=$1", company.ID).Scan(&after); err != nil || after != 2 {
		t.Fatalf("AUDIT changed proposals: count=%d err=%v", after, err)
	}
	// Audit records and provisional role history remain append-only in the disposable database.
}
