package company

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestBoardObservations(t *testing.T) {
	for _, provider := range []string{"greenhouse", "ashby"} {
		t.Run(provider, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "board_snapshots", provider+".json"))
			if err != nil {
				t.Fatal(err)
			}
			var snapshot struct {
				Jobs []struct {
					Title    string `json:"title"`
					Location string `json:"location"`
				} `json:"jobs"`
			}
			if err := json.Unmarshal(data, &snapshot); err != nil {
				t.Fatal(err)
			}
			jobs := make([]map[string]any, 0, len(snapshot.Jobs))
			for _, job := range snapshot.Jobs {
				if provider == "greenhouse" {
					jobs = append(jobs, map[string]any{"title": job.Title, "location": map[string]string{"name": job.Location}})
				} else {
					// Snapshot status was not retained; this is a synthetic listed case.
					jobs = append(jobs, map[string]any{"title": job.Title, "location": job.Location, "isListed": true})
				}
			}
			wire, err := json.Marshal(map[string]any{"jobs": jobs})
			if err != nil {
				t.Fatal(err)
			}
			observed, err := boardObservations(provider, wire)
			if err != nil {
				t.Fatal(err)
			}
			if len(observed) != len(snapshot.Jobs) {
				t.Fatalf("got %d, want %d", len(observed), len(snapshot.Jobs))
			}
			for i, job := range observed {
				if job.Title != snapshot.Jobs[i].Title || job.Location != snapshot.Jobs[i].Location {
					t.Fatalf("observation %d differs from snapshot", i)
				}
			}
		})
	}
	observed, err := boardObservations("ashby", []byte(`{"jobs":[{"title":"A","location":"UK","isListed":false},{"title":"B","location":"UK"},{"title":"C","location":"UK","isListed":true}]}`))
	if err != nil || len(observed) != 1 || observed[0].Title != "C" {
		t.Fatalf("listing visibility handling: %v %v", observed, err)
	}
	for _, bad := range []string{`{}`, `{"jobs":null}`, `not json`} {
		if _, err := boardObservations("greenhouse", []byte(bad)); err == nil {
			t.Fatal("invalid payload accepted")
		}
	}
	jobs := make([]any, maxBoardObservations+1)
	wire, _ := json.Marshal(map[string]any{"jobs": jobs})
	if _, err := boardObservations("greenhouse", wire); err == nil {
		t.Fatal("oversized board accepted")
	}
}
