package catalog

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"strconv"

	"karun.tech/jobagent/internal/audit"
)

type duplicateCandidate struct {
	A        int64  `json:"job_a"`
	B        int64  `json:"job_b"`
	TitleA   string `json:"title_a"`
	TitleB   string `json:"title_b"`
	Location string `json:"location"`
	Reason   string `json:"reason"`
}

// RegisterDuplicates exposes pending candidates and a dismissal action.
func RegisterDuplicates(mux *http.ServeMux, db *sql.DB) {
	mux.HandleFunc("GET /api/v1/job-duplicates", func(w http.ResponseWriter, r *http.Request) {
		var a, b int64
		var err error
		if raw := r.URL.Query().Get("after_a"); raw != "" {
			a, err = strconv.ParseInt(raw, 10, 64)
			if err != nil || a < 0 {
				http.Error(w, "invalid cursor", 400)
				return
			}
		}
		if raw := r.URL.Query().Get("after_b"); raw != "" {
			b, err = strconv.ParseInt(raw, 10, 64)
			if err != nil || b < 0 {
				http.Error(w, "invalid cursor", 400)
				return
			}
		}
		rows, err := db.QueryContext(r.Context(), `SELECT d.job_a,d.job_b,a.title,b.title,a.location,d.reason FROM duplicate_candidates d JOIN jobs a ON a.id=d.job_a JOIN jobs b ON b.id=d.job_b WHERE d.status='pending' AND (d.job_a,d.job_b)>($1,$2) ORDER BY d.job_a,d.job_b LIMIT 100`, a, b)
		if err != nil {
			http.Error(w, "duplicates unavailable", 500)
			return
		}
		defer rows.Close()
		values := make([]duplicateCandidate, 0)
		for rows.Next() {
			var d duplicateCandidate
			if err = rows.Scan(&d.A, &d.B, &d.TitleA, &d.TitleB, &d.Location, &d.Reason); err != nil {
				http.Error(w, "duplicates unavailable", 500)
				return
			}
			values = append(values, d)
		}
		if rows.Err() != nil {
			http.Error(w, "duplicates unavailable", 500)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(values)
	})
	mux.HandleFunc("POST /api/v1/job-duplicates/{a}/{b}/dismiss", func(w http.ResponseWriter, r *http.Request) {
		a, errA := strconv.ParseInt(r.PathValue("a"), 10, 64)
		b, errB := strconv.ParseInt(r.PathValue("b"), 10, 64)
		if errA != nil || errB != nil || a <= 0 || b <= a {
			http.Error(w, "invalid candidate", 400)
			return
		}
		tx, err := db.BeginTx(r.Context(), nil)
		if err != nil {
			http.Error(w, "catalog unavailable", 500)
			return
		}
		defer tx.Rollback()
		result, err := tx.ExecContext(r.Context(), `UPDATE duplicate_candidates SET status='dismissed' WHERE job_a=$1 AND job_b=$2 AND status='pending'`, a, b)
		if err != nil {
			http.Error(w, "catalog unavailable", 500)
			return
		}
		count, err := result.RowsAffected()
		if err != nil {
			http.Error(w, "catalog unavailable", 500)
			return
		}
		if count == 0 {
			http.Error(w, "candidate not found", 404)
			return
		}
		if _, err = audit.Append(r.Context(), tx, audit.Event{Name: "duplicate_dismissed", Actor: "operator", Cause: "manual_review", JobID: &a}); err != nil {
			http.Error(w, "catalog unavailable", 500)
			return
		}
		if err = tx.Commit(); err != nil {
			http.Error(w, "catalog unavailable", 500)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
