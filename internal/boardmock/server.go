// Package boardmock serves recorded public board responses for offline development.
package boardmock

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
)

// Handler serves Greenhouse and Ashby response fixtures from a local directory.
// Only the two captured provider-owned board identities are supported.
func Handler(dir string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var filename string
		switch {
		case r.URL.Path == "/v1/boards/greenhouse/jobs":
			filename = "greenhouse-descriptions.json"
		case r.URL.Path == "/posting-api/job-board/ashby":
			filename = "ashby-descriptions.json"
		default:
			http.NotFound(w, r)
			return
		}
		file, err := os.Open(filepath.Join(dir, filename))
		if err != nil {
			http.Error(w, "fixture unavailable", http.StatusServiceUnavailable)
			return
		}
		defer file.Close()
		const maxFixtureBytes = 8 << 20
		switch r.URL.Query().Get("fixture_status") {
		case "":
		case "429":
			w.Header().Set("Retry-After", "60")
			http.Error(w, "simulated rate limit", http.StatusTooManyRequests)
			return
		case "500":
			http.Error(w, "simulated provider failure", http.StatusInternalServerError)
			return
		default:
			http.Error(w, "unknown fixture status", http.StatusBadRequest)
			return
		}
		data, err := io.ReadAll(io.LimitReader(file, maxFixtureBytes+1))
		if err != nil || len(data) > maxFixtureBytes {
			http.Error(w, "fixture unreadable or oversized", http.StatusInternalServerError)
			return
		}
		if !json.Valid(data) {
			http.Error(w, "invalid fixture", http.StatusInternalServerError)
			return
		}
		var recorded struct {
			Jobs []struct {
				Title       string `json:"title"`
				Location    string `json:"location"`
				Description string `json:"description"`
			} `json:"jobs"`
		}
		if err := json.Unmarshal(data, &recorded); err != nil || recorded.Jobs == nil {
			http.Error(w, "invalid fixture shape", http.StatusInternalServerError)
			return
		}
		jobs := make([]map[string]any, 0, len(recorded.Jobs))
		for _, job := range recorded.Jobs {
			digest := sha256.Sum256([]byte(job.Title + "\x00" + job.Location))
			id := "fixture-" + hex.EncodeToString(digest[:8])
			if filename == "greenhouse-descriptions.json" {
				jobs = append(jobs, map[string]any{"id": binary.BigEndian.Uint64(digest[:8]) & ((1 << 53) - 1), "title": job.Title, "location": map[string]string{"name": job.Location}, "content": job.Description})
			} else {
				jobs = append(jobs, map[string]any{"id": id, "title": job.Title, "location": job.Location, "descriptionPlain": job.Description, "isListed": true})
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Job-Agent-Fixture", "synthetic-projection")
		if err := json.NewEncoder(w).Encode(map[string]any{"jobs": jobs}); err != nil {
			return
		}
	})
}
