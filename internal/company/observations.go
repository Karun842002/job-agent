package company

import (
	"encoding/json"
	"errors"
	"strings"

	"karun.tech/jobagent/internal/tiers"
)

// maxBoardObservations bounds memory and downstream work for a single initial read.
// Oversized boards are rejected rather than silently dropping potential matches.
const maxBoardObservations = 1000

func boardObservations(provider string, data []byte) ([]tiers.Observation, error) {
	var response struct {
		Jobs []struct {
			Title    string          `json:"title"`
			Location json.RawMessage `json:"location"`
			IsListed *bool           `json:"isListed"`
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
		result = append(result, tiers.Observation{Title: title, Location: location})
	}
	return result, nil
}
