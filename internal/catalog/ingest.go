package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// ErrPendingPolicy indicates that some jobs await an eligible role policy.
var ErrPendingPolicy = errors.New("snapshot has jobs awaiting role policy")

// Ingest applies one stored complete snapshot. allow checks each job's policy
// within the same transaction, including any necessary policy locks.
func Ingest(ctx context.Context, db *sql.DB, runID int64, grace time.Duration, allowBoard func(context.Context, *sql.Tx) error, allow func(context.Context, *sql.Tx, Job) (bool, error)) error {
	if db == nil || runID <= 0 || grace <= 0 || allowBoard == nil || allow == nil {
		return errors.New("snapshot, grace and job policy are required")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var boardID, companyID int64
	var provider string
	var data []byte
	var observed time.Time
	var live bool
	err = tx.QueryRowContext(ctx, `SELECT b.id,b.company_id,b.provider,s.payload,s.captured_at,s.is_live_observation FROM board_poll_snapshots s JOIN board_poll_runs r ON r.id=s.run_id JOIN ats_boards b ON b.id=r.board_id WHERE s.run_id=$1 AND r.outcome='success' AND r.step_mode='LIVE'`, runID).Scan(&boardID, &companyID, &provider, &data, &observed, &live)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1)`, boardID); err != nil {
		return err
	}
	if err := allowBoard(ctx, tx); err != nil {
		return err
	}
	var done bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM catalog_ingested_snapshots WHERE run_id=$1)`, runID).Scan(&done); err != nil {
		return err
	}
	if done {
		return nil
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO board_catalog_state(board_id) VALUES($1) ON CONFLICT DO NOTHING`, boardID); err != nil {
		return err
	}
	var lastLive, lastOffline sql.NullTime
	if err = tx.QueryRowContext(ctx, `SELECT last_live_at,last_offline_at FROM board_catalog_state WHERE board_id=$1 FOR UPDATE`, boardID).Scan(&lastLive, &lastOffline); err != nil {
		return err
	}
	if live && lastLive.Valid && !observed.After(lastLive.Time) || !live && lastOffline.Valid && !observed.After(lastOffline.Time) {
		if _, err = tx.ExecContext(ctx, `DELETE FROM catalog_pending_attempts WHERE run_id=$1`, runID); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `DELETE FROM catalog_pending_attempts WHERE run_id=$1`, runID); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO catalog_ingested_snapshots(run_id) VALUES($1)`, runID); err != nil {
			return err
		}
		return tx.Commit()
	}

	sourceClass := "offline"
	if live {
		sourceClass = "live"
	}
	jobs, err := Normalize(provider, data)
	if err != nil {
		return err
	}
	allAllowed := true
	seen := make([]string, 0, len(jobs))
	for _, job := range jobs {
		permitted, err := allow(ctx, tx, job)
		if err != nil {
			return err
		}
		if !permitted {
			allAllowed = false
			continue
		}
		data, hash, err := jobContent(job)
		if err != nil {
			return err
		}
		var jobID int64
		var previous string
		err = tx.QueryRowContext(ctx, `SELECT j.id,j.current_hash FROM source_jobs s JOIN jobs j ON j.id=s.job_id WHERE s.board_id=$1 AND s.source_job_id=$2 AND s.source_class=$3 FOR UPDATE OF s,j`, boardID, job.SourceID, sourceClass).Scan(&jobID, &previous)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			err = tx.QueryRowContext(ctx, `INSERT INTO jobs(company_id,title,location,canonical_url,first_seen_at,last_seen_at,last_changed_at,current_hash,source_class) VALUES($1,$2,$3,$4,$5,$5,$5,$6,$7) RETURNING id`, companyID, job.Title, job.Location, job.URL, observed, hash, sourceClass).Scan(&jobID)
			if err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, `INSERT INTO source_jobs(board_id,source_job_id,job_id,last_seen_run_id,source_class) VALUES($1,$2,$3,$4,$5)`, boardID, job.SourceID, jobID, runID, sourceClass); err != nil {
				return err
			}
			if job.Location != "" {
				_, err = tx.ExecContext(ctx, `INSERT INTO duplicate_candidates(job_a,job_b,reason) SELECT LEAST(j.id,$1),GREATEST(j.id,$1),'matching title and location' FROM jobs j JOIN source_jobs sj ON sj.job_id=j.id WHERE j.id<>$1 AND j.company_id=$2 AND j.source_class=$6 AND sj.board_id<>$3 AND lower(btrim(j.title))=lower(btrim($4)) AND lower(btrim(j.location))=lower(btrim($5)) ON CONFLICT DO NOTHING`, jobID, companyID, boardID, job.Title, job.Location, sourceClass)
				if err != nil {
					return err
				}
			}

		case err != nil:
			return err
		default:
			_, err = tx.ExecContext(ctx, `UPDATE jobs SET title=$2,location=$3,canonical_url=$4,last_seen_at=GREATEST(last_seen_at,$5),last_changed_at=CASE WHEN current_hash<>$6 THEN $5 ELSE last_changed_at END,current_hash=$6,state='open' WHERE id=$1`, jobID, job.Title, job.Location, job.URL, observed, hash)
			if err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, `UPDATE source_jobs SET last_seen_run_id=$1,missing_complete_snapshots=0,missing_since=NULL WHERE board_id=$2 AND source_job_id=$3 AND source_class=$4`, runID, boardID, job.SourceID, sourceClass); err != nil {
				return err
			}
		}
		if previous != hash {
			_, err = tx.ExecContext(ctx, `INSERT INTO job_versions(job_id,version,content_hash,snapshot_run_id,content,created_at) SELECT $1,COALESCE(max(version),0)+1,$2,$3,$4,$5 FROM job_versions WHERE job_id=$1`, jobID, hash, runID, data, observed)
			if err != nil {
				return err
			}
		}
		seen = append(seen, job.SourceID)
	}
	if live && allAllowed {
		rows, err := tx.QueryContext(ctx, `SELECT j.title FROM source_jobs s JOIN jobs j ON j.id=s.job_id WHERE s.board_id=$1 AND s.source_class='live' AND NOT(s.source_job_id=ANY($2::text[]))`, boardID, seen)
		if err != nil {
			return err
		}
		var missingTitles []string
		for rows.Next() {
			var title string
			if err := rows.Scan(&title); err != nil {
				rows.Close()
				return err
			}
			missingTitles = append(missingTitles, title)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		for _, title := range missingTitles {
			permitted, err := allow(ctx, tx, Job{Title: title})
			if err != nil {
				return err
			}
			if !permitted {
				allAllowed = false
				break
			}
		}
	}
	if live && allAllowed {
		_, err = tx.ExecContext(ctx, `UPDATE source_jobs SET missing_complete_snapshots=missing_complete_snapshots+1,missing_since=COALESCE(missing_since,$2) WHERE board_id=$1 AND source_class='live' AND NOT(source_job_id=ANY($3::text[]))`, boardID, observed, seen)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE jobs j SET state='closed' FROM source_jobs s WHERE s.job_id=j.id AND s.board_id=$1 AND s.source_class='live' AND s.missing_complete_snapshots>=2 AND s.missing_since <= $2::timestamptz-($3 * interval '1 second')`, boardID, observed, grace.Seconds())
		if err != nil {
			return err
		}
	}
	if !allAllowed {
		if _, err = tx.ExecContext(ctx, `INSERT INTO catalog_pending_attempts(run_id,attempted_at) VALUES($1,now()) ON CONFLICT(run_id) DO UPDATE SET attempted_at=EXCLUDED.attempted_at`, runID); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		return ErrPendingPolicy
	}
	if live {
		if _, err = tx.ExecContext(ctx, `UPDATE board_catalog_state SET last_live_at=$2 WHERE board_id=$1`, boardID, observed); err != nil {
			return err
		}
	} else {
		if _, err = tx.ExecContext(ctx, `UPDATE board_catalog_state SET last_offline_at=$2 WHERE board_id=$1`, boardID, observed); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM catalog_pending_attempts WHERE run_id=$1`, runID); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO catalog_ingested_snapshots(run_id) VALUES($1)`, runID); err != nil {
		return fmt.Errorf("record ingestion: %w", err)
	}
	return tx.Commit()
}
