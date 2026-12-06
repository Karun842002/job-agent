package company

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"karun.tech/jobagent/internal/tiers"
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
	oversizedContent, err := json.Marshal(map[string]any{"jobs": []any{map[string]any{"title": "fixture", "location": map[string]string{"name": "UK"}, "content": strings.Repeat("x", maxPostingTextBytes+1)}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := boardObservations("greenhouse", oversizedContent); err == nil {
		t.Fatal("oversized content accepted")
	}
	jobs := make([]any, maxBoardObservations+1)
	wire, _ := json.Marshal(map[string]any{"jobs": jobs})
	if _, err := boardObservations("greenhouse", wire); err == nil {
		t.Fatal("oversized board accepted")
	}
}

func TestSkillsOnlyFromPublicDescriptions(t *testing.T) {
	for _, tc := range []struct {
		provider, skill string
		index           int
	}{{"greenhouse", "Salesforce", 1}, {"ashby", "Python", 2}} {
		t.Run(tc.provider, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "board_snapshots", tc.provider+"-descriptions.json"))
			if err != nil {
				t.Fatal(err)
			}
			var fixture struct {
				Jobs []struct {
					Title       string `json:"title"`
					Location    string `json:"location"`
					Description string `json:"description"`
				} `json:"jobs"`
			}
			if err := json.Unmarshal(data, &fixture); err != nil || len(fixture.Jobs) <= tc.index {
				t.Fatalf("fixture: %v", err)
			}
			job := fixture.Jobs[tc.index]
			wireJob := map[string]any{"title": job.Title}
			if tc.provider == "greenhouse" {
				wireJob["location"] = map[string]string{"name": job.Location}
				wireJob["content"] = job.Description
			} else {
				wireJob["location"] = job.Location
				wireJob["descriptionPlain"] = job.Description
				wireJob["isListed"] = true
			}
			wire, err := json.Marshal(map[string]any{"jobs": []any{wireJob}})
			if err != nil {
				t.Fatal(err)
			}
			observations, err := boardObservations(tc.provider, wire)
			if err != nil || len(observations) != 1 {
				t.Fatalf("observations: %v", err)
			}
			facts := []tiers.KnowledgeFact{{Kind: "experience", Value: "synthetic"}, {Kind: "preferred_location", Value: job.Location}, {Kind: "target_title", Value: "Unrelated title"}, {Kind: "skill", Value: tc.skill}}
			evidence := tiers.EvaluateObservation(facts, observations[0], tiers.Matches)
			if evidence.Title == tiers.Matches || evidence.Skills != tiers.Matches || !tiers.Relevant(evidence) {
				t.Fatalf("skills-only evidence: %+v", evidence)
			}
			facts[3].Value = "fictional nonexistent skill"
			if tiers.Relevant(tiers.EvaluateObservation(facts, observations[0], tiers.Matches)) {
				t.Fatal("unmatched skill qualified")
			}
		})
	}
}

func TestDescriptionFixturesExcludeContactDetails(t *testing.T) {
	patterns := []*regexp.Regexp{
		regexp.MustCompile(`(?i)[a-z0-9._%+\-]+@[a-z0-9.\-]+\.[a-z]{2,}`),
		regexp.MustCompile(`(?i)https?://`),
		regexp.MustCompile(`(?:\+?\d[\d .()\-]{7,}\d)`),
	}
	for _, provider := range []string{"greenhouse", "ashby"} {
		data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "board_snapshots", provider+"-descriptions.json"))
		if err != nil {
			t.Fatal(err)
		}
		var fixture struct {
			Jobs []struct {
				Description string `json:"description"`
			} `json:"jobs"`
		}
		if err := json.Unmarshal(data, &fixture); err != nil || len(fixture.Jobs) == 0 || len(fixture.Jobs) > 3 {
			t.Fatalf("invalid bounded fixture %s: %v", provider, err)
		}
		for _, job := range fixture.Jobs {
			if len(job.Description) < 300 {
				t.Fatalf("%s description missing", provider)
			}
			for _, pattern := range patterns {
				if pattern.MatchString(job.Description) {
					t.Fatalf("%s description contains a contact pattern", provider)
				}
			}
		}
	}
}
