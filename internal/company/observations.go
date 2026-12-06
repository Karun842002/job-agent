package company

import (
	"encoding/json"
	"errors"
	"strings"

	"karun.tech/jobagent/internal/platform/skillterms"
	"karun.tech/jobagent/internal/tiers"
)

// maxBoardObservations bounds memory and downstream work for a single initial read.
// Oversized boards are rejected rather than silently dropping potential matches.
const maxBoardObservations = 1000
const maxPostingTextBytes = 64 << 10
const maxBoardSkillTerms = 200000

func boardObservations(provider string, data []byte) ([]tiers.Observation, error) {
	var response struct {
		Jobs []struct {
			Title            string          `json:"title"`
			Location         json.RawMessage `json:"location"`
			IsListed         *bool           `json:"isListed"`
			Content          string          `json:"content"`
			DescriptionPlain string          `json:"descriptionPlain"`
			DescriptionHTML  string          `json:"descriptionHtml"`
		} `json:"jobs"`
	}
	if provider != "greenhouse" && provider != "ashby" {
		return nil, errors.New("unsupported provider")
	}
	if err := json.Unmarshal(data, &response); err != nil || response.Jobs == nil {
		return nil, errors.New("invalid board listings")
	}
	if len(response.Jobs) > maxBoardObservations {
		return nil, errors.New("board listings exceed initial read limit")
	}
	result := make([]tiers.Observation, 0, len(response.Jobs))
	totalTerms := 0
	for _, job := range response.Jobs {
		// Ashby's explicitly unlisted and unknown listing status cannot establish
		// a public posting. Greenhouse's public jobs endpoint has no such field.
		if provider == "ashby" && (job.IsListed == nil || !*job.IsListed) {
			continue
		}
		var location string
		if provider == "greenhouse" {
			var value struct {
				Name string `json:"name"`
			}
			if err := json.Unmarshal(job.Location, &value); err != nil {
				continue
			}
			location = value.Name
		} else if err := json.Unmarshal(job.Location, &location); err != nil {
			continue
		}
		title := strings.TrimSpace(job.Title)
		location = strings.TrimSpace(location)
		if title == "" || location == "" {
			continue
		}
		content := job.Content
		if provider == "ashby" {
			content = job.DescriptionPlain
			if content == "" {
				content = job.DescriptionHTML
			}
		}
		if len(content) > maxPostingTextBytes {
			return nil, errors.New("posting content exceeds initial read limit")
		}
		if provider == "greenhouse" || (provider == "ashby" && job.DescriptionPlain == "") {
			var err error
			content, err = skillterms.Text(content)
			if err != nil {
				return nil, err
			}
		}
		terms := skillterms.FingerprintMany(title, content)
		totalTerms += len(terms)
		if totalTerms > maxBoardSkillTerms {
			return nil, errors.New("board skill terms exceed initial read limit")
		}
		result = append(result, tiers.Observation{Title: title, Location: location, SkillTerms: terms})
	}
	return result, nil
}
