package catalog

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type searchJob struct {
	ID          int64     `json:"id"`
	CompanyID   int64     `json:"company_id"`
	SourceClass string    `json:"source_class"`
	Title       string    `json:"title"`
	Location    string    `json:"location"`
	URL         string    `json:"url"`
	State       string    `json:"state"`
	LastSeen    time.Time `json:"last_seen_at"`
}

// Register adds authenticated catalog endpoints to the parent API mux.
func Register(mux *http.ServeMux, db *sql.DB) {
	mux.HandleFunc("GET /api/v1/jobs", func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		after := int64(0)
		var err error
		if raw := query.Get("after"); raw != "" {
			after, err = strconv.ParseInt(raw, 10, 64)
			if err != nil || after < 0 {
				http.Error(w, "invalid cursor", http.StatusBadRequest)
				return
			}
		}
		state := query.Get("state")
		class := query.Get("source_class")
		search := strings.TrimSpace(query.Get("q"))
		if state != "" && state != "open" && state != "closed" || class != "" && class != "live" && class != "offline" || len(search) > 200 {
			http.Error(w, "invalid filter", http.StatusBadRequest)
			return
		}
		rows, err := db.QueryContext(r.Context(), `SELECT id,company_id,source_class,title,location,canonical_url,state,last_seen_at FROM jobs WHERE id>$1 AND ($2='' OR state=$2) AND ($3='' OR source_class=$3) AND ($4='' OR strpos(lower(title),lower($4))>0 OR strpos(lower(location),lower($4))>0) ORDER BY id LIMIT 100`, after, state, class, search)
		if err != nil {
			http.Error(w, "catalog unavailable", http.StatusInternalServerError)
			return
		}
		defer rows.Close()
		values := make([]searchJob, 0)
		for rows.Next() {
			var value searchJob
			if err = rows.Scan(&value.ID, &value.CompanyID, &value.SourceClass, &value.Title, &value.Location, &value.URL, &value.State, &value.LastSeen); err != nil {
				http.Error(w, "catalog unavailable", http.StatusInternalServerError)
				return
			}
			values = append(values, value)
		}
		if rows.Err() != nil {
			http.Error(w, "catalog unavailable", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(values)
	})
}
