package catalog

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"
)

type jobVersion struct {
	Version       int             `json:"version"`
	Hash          string          `json:"content_hash"`
	SnapshotRunID int64           `json:"snapshot_run_id"`
	Content       json.RawMessage `json:"content"`
	CreatedAt     time.Time       `json:"created_at"`
}

// RegisterDetails adds job version history to the authenticated API mux.
func RegisterDetails(mux *http.ServeMux, db *sql.DB) {
	mux.HandleFunc("GET /api/v1/jobs/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id <= 0 {
			http.Error(w, "invalid job ID", 400)
			return
		}
		before := int64(2147483648)
		if raw := r.URL.Query().Get("before"); raw != "" {
			before, err = strconv.ParseInt(raw, 10, 64)
			if err != nil || before <= 0 {
				http.Error(w, "invalid version cursor", 400)
				return
			}
		}
		var job searchJob
		err = db.QueryRowContext(r.Context(), `SELECT id,company_id,source_class,title,location,canonical_url,state,last_seen_at FROM jobs WHERE id=$1`, id).Scan(&job.ID, &job.CompanyID, &job.SourceClass, &job.Title, &job.Location, &job.URL, &job.State, &job.LastSeen)
		if errors.Is(err, sql.ErrNoRows) {
			http.Error(w, "job not found", 404)
			return
		}
		if err != nil {
			http.Error(w, "catalog unavailable", 500)
			return
		}
		rows, err := db.QueryContext(r.Context(), `SELECT version,content_hash,snapshot_run_id,content,created_at FROM job_versions WHERE job_id=$1 AND version::bigint<$2::bigint ORDER BY version DESC LIMIT 100`, id, before)
		if err != nil {
			http.Error(w, "catalog unavailable", 500)
			return
		}
		defer rows.Close()
		versions := make([]jobVersion, 0)
		for rows.Next() {
			var v jobVersion
			if err = rows.Scan(&v.Version, &v.Hash, &v.SnapshotRunID, &v.Content, &v.CreatedAt); err != nil {
				http.Error(w, "catalog unavailable", 500)
				return
			}
			versions = append(versions, v)
		}
		if rows.Err() != nil {
			http.Error(w, "catalog unavailable", 500)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"job": job, "versions": versions})
	})
}
