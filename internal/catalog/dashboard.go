package catalog

import (
	"database/sql"
	"html/template"
	"net/http"
	"strconv"
)

type boardCoverage struct {
	ID       int64
	Company  string
	Provider string
	Board    string
	State    string
	LastLive sql.NullTime
	LiveJobs int64
}

var dashboardTemplate = template.Must(template.New("dashboard").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>Board coverage</title><style>body{font-family:system-ui,sans-serif;background:#f7f8fa;color:#17212c;margin:0;padding:2rem}main{max-width:1100px;margin:auto}table{width:100%;border-collapse:collapse;background:white}th,td{text-align:left;padding:.8rem;border-bottom:1px solid #dce2e8}th{font-size:.85rem;color:#475668}a{color:#1654a5}form{display:flex;gap:.5rem;margin:1rem 0}input,button{font:inherit;padding:.55rem} @media(max-width:650px){main{overflow-x:auto}body{padding:1rem}}</style></head>
<body><main><h1>Board coverage</h1><p><a href="/api/v1/job-duplicates">Review possible duplicates</a></p><form action="/api/v1/jobs" method="get"><label for="q">Search jobs</label><input id="q" name="q"><button>Search</button></form>
<table><thead><tr><th>Company</th><th>Provider</th><th>Board</th><th>Status</th><th>Last live poll (UTC)</th><th>Live jobs</th></tr></thead><tbody>{{range .Boards}}<tr><td>{{.Company}}</td><td>{{.Provider}}</td><td>{{.Board}}</td><td>{{.State}}</td><td>{{if .LastLive.Valid}}{{.LastLive.Time.Format "2006-01-02 15:04"}}{{else}}Never{{end}}</td><td>{{.LiveJobs}}</td></tr>{{else}}<tr><td colspan="6">No registered boards</td></tr>{{end}}</tbody></table>{{if .Next}}<p><a href="?after={{.Next}}">Next page</a></p>{{end}}</main></body></html>`))

// RegisterDashboard exposes board coverage through the authenticated API mux.
func RegisterDashboard(mux *http.ServeMux, db *sql.DB) {
	mux.HandleFunc("GET /api/v1/dashboard", func(w http.ResponseWriter, r *http.Request) {
		after := int64(0)
		if raw := r.URL.Query().Get("after"); raw != "" {
			var err error
			after, err = strconv.ParseInt(raw, 10, 64)
			if err != nil || after < 0 {
				http.Error(w, "invalid cursor", 400)
				return
			}
		}
		rows, err := db.QueryContext(r.Context(), `SELECT b.id,c.name,b.provider,b.board_key,b.state,(SELECT max(s.captured_at) FROM board_poll_snapshots s JOIN board_poll_runs r ON r.id=s.run_id WHERE r.board_id=b.id AND s.is_live_observation),(SELECT count(*) FROM source_jobs sj JOIN jobs j ON j.id=sj.job_id WHERE sj.board_id=b.id AND sj.source_class='live' AND j.state='open') FROM ats_boards b JOIN companies c ON c.id=b.company_id WHERE b.id>$1 ORDER BY b.id LIMIT 101`, after)
		if err != nil {
			http.Error(w, "dashboard unavailable", http.StatusInternalServerError)
			return
		}
		defer rows.Close()
		values := make([]boardCoverage, 0)
		for rows.Next() {
			var value boardCoverage
			if err = rows.Scan(&value.ID, &value.Company, &value.Provider, &value.Board, &value.State, &value.LastLive, &value.LiveJobs); err != nil {
				http.Error(w, "dashboard unavailable", http.StatusInternalServerError)
				return
			}
			values = append(values, value)
		}
		if rows.Err() != nil {
			http.Error(w, "dashboard unavailable", http.StatusInternalServerError)
			return
		}
		next := int64(0)
		if len(values) > 100 {
			next = values[99].ID
			values = values[:100]
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = dashboardTemplate.Execute(w, struct {
			Boards []boardCoverage
			Next   int64
		}{values, next})
	})
}
