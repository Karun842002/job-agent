package monitor

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"
)

// Load reads recent cron invocations and eligible board poll history.
func Load(ctx context.Context, db *sql.DB) ([]Run, []Board, error) {
	rows, err := db.QueryContext(ctx, `SELECT job_name,started_at,finished_at,outcome FROM cron_runs WHERE job_name IN ('discover-companies','poll-boards') AND (run_id IN (SELECT DISTINCT ON(job_name) run_id FROM cron_runs WHERE job_name IN ('discover-companies','poll-boards') ORDER BY job_name,started_at DESC) OR run_id IN (SELECT DISTINCT ON(job_name) run_id FROM cron_runs WHERE job_name IN ('discover-companies','poll-boards') AND outcome='SUCCESS' ORDER BY job_name,started_at DESC))`)
	if err != nil {
		return nil, nil, err
	}
	var runs []Run
	for rows.Next() {
		var run Run
		var finished sql.NullTime
		if err = rows.Scan(&run.Job, &run.Started, &finished, &run.Outcome); err != nil {
			rows.Close()
			return nil, nil, err
		}
		if finished.Valid {
			run.Finished = &finished.Time
		}
		runs = append(runs, run)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return nil, nil, err
	}
	rows.Close()
	rows, err = db.QueryContext(ctx, `SELECT b.id,s.next_due_at,s.scheduled_since,COALESCE(ct.settings->>'poll_interval',''),(SELECT max(bs.captured_at) FROM board_poll_snapshots bs JOIN board_poll_runs r ON r.id=bs.run_id WHERE r.board_id=b.id AND bs.is_live_observation),(SELECT count(*) FROM board_poll_runs f WHERE f.board_id=b.id AND f.source_mode='live' AND f.step_mode='LIVE' AND f.outcome='failed' AND f.id>COALESCE((SELECT max(ok.id) FROM board_poll_runs ok WHERE ok.board_id=b.id AND ok.source_mode='live' AND ok.step_mode='LIVE' AND ok.outcome='success'),0)),COALESCE((SELECT retry_class FROM board_poll_runs WHERE board_id=b.id AND source_mode='live' AND step_mode='LIVE' ORDER BY id DESC LIMIT 1),''),COALESCE((SELECT jsonb_array_length(convert_from(bs.payload,'UTF8')::jsonb->'jobs') FROM board_poll_snapshots bs JOIN board_poll_runs br ON br.id=bs.run_id WHERE br.board_id=b.id AND bs.is_live_observation ORDER BY bs.captured_at DESC,br.id DESC LIMIT 1)=0 AND (SELECT jsonb_array_length(convert_from(bs.payload,'UTF8')::jsonb->'jobs') FROM board_poll_snapshots bs JOIN board_poll_runs br ON br.id=bs.run_id WHERE br.board_id=b.id AND bs.is_live_observation ORDER BY bs.captured_at DESC,br.id DESC OFFSET 1 LIMIT 1)=0 AND (SELECT count(*) FROM board_poll_snapshots bs JOIN board_poll_runs br ON br.id=bs.run_id WHERE br.board_id=b.id AND bs.is_live_observation AND jsonb_array_length(convert_from(bs.payload,'UTF8')::jsonb->'jobs')>0)>=3,false),COALESCE((SELECT latest.maximum_count*2 < baseline.average_count FROM (SELECT max(recent.job_count) AS maximum_count,count(*) AS sample_count FROM (SELECT jsonb_array_length(convert_from(s2.payload,'UTF8')::jsonb->'jobs') AS job_count FROM board_poll_snapshots s2 JOIN board_poll_runs r2 ON r2.id=s2.run_id WHERE r2.board_id=b.id AND s2.is_live_observation ORDER BY s2.captured_at DESC,r2.id DESC LIMIT 2) recent) latest CROSS JOIN (SELECT avg(prior.job_count) AS average_count,count(*) AS sample_count FROM (SELECT jsonb_array_length(convert_from(s3.payload,'UTF8')::jsonb->'jobs') AS job_count FROM board_poll_snapshots s3 JOIN board_poll_runs r3 ON r3.id=s3.run_id WHERE r3.board_id=b.id AND s3.is_live_observation ORDER BY s3.captured_at DESC,r3.id DESC OFFSET 2 LIMIT 3) prior) baseline WHERE latest.sample_count=2 AND baseline.sample_count=3 AND baseline.average_count>0),false) FROM board_poll_schedule s JOIN ats_boards b ON b.id=s.board_id JOIN companies c ON c.id=b.company_id JOIN policy_tiers ct ON ct.axis='company' AND ct.id=c.company_tier_id JOIN policy_versions p ON p.version=(SELECT max(version) FROM policy_versions) LEFT JOIN step_defaults d ON d.policy_version=p.version AND d.step_key='poll_jobs' LEFT JOIN tier_step_modes cm ON cm.policy_version=p.version AND cm.axis='company' AND cm.tier_id=ct.id AND cm.step_key='poll_jobs' JOIN source_policies host ON host.source=CASE b.provider WHEN 'greenhouse' THEN 'boards-api.greenhouse.io' WHEN 'ashby' THEN 'api.ashbyhq.com' ELSE '' END JOIN source_policies board ON board.source='board:'||b.provider||':'||b.board_key WHERE b.state IN ('verified','degraded') AND p.global_enabled AND ct.enabled AND c.company_tier_id NOT IN ('UNASSIGNED','EXCLUDED') AND host.poll_allowed AND board.poll_allowed AND COALESCE(cm.mode,d.mode,'OFF')='LIVE' AND EXISTS(SELECT 1 FROM role_families f JOIN policy_tiers rt ON rt.axis='role' AND rt.id=f.role_tier_id LEFT JOIN tier_step_modes rm ON rm.policy_version=p.version AND rm.axis='role' AND rm.tier_id=rt.id AND rm.step_key='poll_jobs' WHERE rt.enabled AND rt.id NOT IN ('UNASSIGNED','EXCLUDED') AND COALESCE(rm.mode,d.mode,'OFF')='LIVE')`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var boards []Board
	for rows.Next() {
		var board Board
		var last sql.NullTime
		var cadence string
		if err = rows.Scan(&board.ID, &board.Due, &board.ScheduledSince, &cadence, &last, &board.Failures, &board.LastClass, &board.UnexpectedEmpty, &board.CoverageDrop); err != nil {
			return nil, nil, err
		}
		if cadence != "" {
			board.Cadence, err = time.ParseDuration(cadence)
			if err != nil || board.Cadence <= 0 {
				return nil, nil, errors.New("invalid board tier poll interval")
			}
		}
		if last.Valid {
			board.LastLive = &last.Time
		}
		boards = append(boards, board)
	}
	return runs, boards, rows.Err()
}

// Persist updates alert state and returns findings whose cooldown has expired.
func Persist(ctx context.Context, db *sql.DB, now time.Time, cooldown time.Duration, findings []Finding) ([]Finding, error) {
	if cooldown <= 0 {
		return nil, errors.New("positive alert cooldown required")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(1948737202)`); err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(findings))
	emitted := make([]Finding, 0)
	for _, f := range findings {
		keys = append(keys, f.Fingerprint)
		var previous time.Time
		var active bool
		err = tx.QueryRowContext(ctx, `SELECT last_emitted_at,active FROM monitor_alerts WHERE fingerprint=$1 FOR UPDATE`, f.Fingerprint).Scan(&previous, &active)
		emit := errors.Is(err, sql.ErrNoRows) || err == nil && (!active || !previous.Add(cooldown).After(now))
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		if emit {
			payload, marshalErr := json.Marshal(f)
			if marshalErr != nil {
				return nil, marshalErr
			}
			if _, err = tx.ExecContext(ctx, `INSERT INTO monitor_alert_outbox(payload,created_at) VALUES($1,$2)`, payload, now); err != nil {
				return nil, err
			}
			emitted = append(emitted, f)
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO monitor_alerts(fingerprint,reason,subject,owner,action,runbook,first_seen_at,last_seen_at,last_emitted_at,active,missed_runs) VALUES($1,$2,$3,$4,$5,$6,$7,$7,$7,true,$9) ON CONFLICT(fingerprint) DO UPDATE SET reason=EXCLUDED.reason,missed_runs=EXCLUDED.missed_runs,subject=EXCLUDED.subject,owner=EXCLUDED.owner,action=EXCLUDED.action,runbook=EXCLUDED.runbook,last_seen_at=EXCLUDED.last_seen_at,last_emitted_at=CASE WHEN $8 THEN EXCLUDED.last_emitted_at ELSE monitor_alerts.last_emitted_at END,active=true`, f.Fingerprint, f.Reason, f.Subject, f.Owner, f.Action, f.Runbook, now, emit, f.MissedRuns)
		if err != nil {
			return nil, fmt.Errorf("save alert: %w", err)
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE monitor_alerts SET active=false WHERE active AND NOT(fingerprint=ANY($1::text[]))`, keys); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return emitted, nil
}

// Drain writes pending durable alerts and marks each delivered after the write.
// A crash after a write and before commit can repeat that alert on recovery.
func Drain(ctx context.Context, db *sql.DB, out io.Writer) error {
	for {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		var id int64
		var payload []byte
		err = tx.QueryRowContext(ctx, `SELECT id,payload FROM monitor_alert_outbox WHERE sent_at IS NULL ORDER BY id FOR UPDATE SKIP LOCKED LIMIT 1`).Scan(&id, &payload)
		if errors.Is(err, sql.ErrNoRows) {
			tx.Rollback()
			return nil
		}
		if err != nil {
			tx.Rollback()
			return err
		}
		if _, err = fmt.Fprintln(out, string(payload)); err != nil {
			tx.Rollback()
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE monitor_alert_outbox SET sent_at=now() WHERE id=$1`, id); err != nil {
			tx.Rollback()
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
	}
}
