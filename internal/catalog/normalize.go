// Package catalog normalizes and versions provider job listings.
package catalog

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Job is the canonical subset retained from a provider listing.
type Job struct {
	SourceID    string `json:"source_id"`
	Title       string `json:"title"`
	Location    string `json:"location"`
	URL         string `json:"url"`
	Description string `json:"description"`
}

// Normalize returns all publicly listed jobs from a complete provider response.
func Normalize(provider string, data []byte) ([]Job, error) {
	var response struct {
		Jobs []json.RawMessage `json:"jobs"`
	}
	if err := json.Unmarshal(data, &response); err != nil || response.Jobs == nil {
		return nil, errors.New("invalid board snapshot")
	}
	jobs := make([]Job, 0, len(response.Jobs))
	seen := make(map[string]bool)
	for _, raw := range response.Jobs {
		var job Job
		switch provider {
		case "greenhouse":
			var item struct {
				ID       int64  `json:"id"`
				Title    string `json:"title"`
				Location struct {
					Name string `json:"name"`
				} `json:"location"`
				URL     string `json:"absolute_url"`
				Content string `json:"content"`
			}
			if err := json.Unmarshal(raw, &item); err != nil || item.ID <= 0 {
				return nil, errors.New("invalid greenhouse listing")
			}
			job = Job{SourceID: fmt.Sprint(item.ID), Title: item.Title, Location: item.Location.Name, URL: item.URL, Description: item.Content}
		case "ashby":
			var item struct {
				ID          string `json:"id"`
				Title       string `json:"title"`
				Location    string `json:"location"`
				URL         string `json:"jobUrl"`
				Description string `json:"descriptionPlain"`
				HTML        string `json:"descriptionHtml"`
				Listed      *bool  `json:"isListed"`
			}
			if err := json.Unmarshal(raw, &item); err != nil {
				return nil, errors.New("invalid ashby listing")
			}
			if item.Listed == nil {
				return nil, errors.New("ashby listing status is unknown")
			}
			if !*item.Listed {
				continue
			}
			id := item.ID
			if id == "" {
				id = item.URL
			}
			description := item.Description
			if description == "" {
				description = item.HTML
			}
			job = Job{SourceID: id, Title: item.Title, Location: item.Location, URL: item.URL, Description: description}
		default:
			return nil, errors.New("unsupported provider")
		}
		job.Title = strings.TrimSpace(job.Title)
		job.Location = strings.TrimSpace(job.Location)
		job.SourceID = strings.TrimSpace(job.SourceID)
		if job.SourceID == "" || job.Title == "" || seen[job.SourceID] {
			return nil, errors.New("missing or duplicated job identity")
		}
		seen[job.SourceID] = true
		jobs = append(jobs, job)
	}
	return jobs, nil
}

func jobContent(job Job) ([]byte, string, error) {
	data, err := json.Marshal(job)
	if err != nil {
		return nil, "", err
	}
	digest := sha256.Sum256(data)
	return data, hex.EncodeToString(digest[:]), nil
}
