package boardpoll

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
)

// shadowDiff compares provider observations, not hypothetical catalog writes.
// It contains counts only, avoiding raw postings and identifiers in audit data.
func shadowDiff(boardID int64, provider, mode string, previous, current []byte) ([]byte, error) {
	before := map[string][32]byte{}
	if previous != nil {
		var err error
		before, err = observationHashes(provider, previous)
		if err != nil {
			return nil, err
		}
	}
	after, err := observationHashes(provider, current)
	if err != nil {
		return nil, err
	}
	added, changed, removed := 0, 0, 0
	for key, hash := range after {
		old, exists := before[key]
		if !exists {
			added++
		} else if old != hash {
			changed++
		}
	}
	for key := range before {
		if _, exists := after[key]; !exists {
			removed++
		}
	}
	return json.Marshal(map[string]any{"board_id": boardID, "source_mode": mode, "has_live_baseline": previous != nil, "observed_added": added, "observed_changed": changed, "observed_removed": removed})
}

func observationHashes(provider string, data []byte) (map[string][32]byte, error) {
	var response struct {
		Jobs []json.RawMessage `json:"jobs"`
	}
	if err := json.Unmarshal(data, &response); err != nil || response.Jobs == nil {
		return nil, errors.New("invalid observation for shadow diff")
	}
	result := make(map[string][32]byte, len(response.Jobs))
	for _, raw := range response.Jobs {
		var item struct {
			ID     json.RawMessage `json:"id"`
			URL    string          `json:"jobUrl"`
			Listed *bool           `json:"isListed"`
		}
		if err := json.Unmarshal(raw, &item); err != nil {
			return nil, err
		}
		if provider == "ashby" && item.Listed != nil && !*item.Listed {
			continue
		}
		key := string(item.ID)
		if provider == "ashby" && (key == "" || key == "null" || key == `""`) {
			key = item.URL
		}
		if key == "" || key == "null" {
			return nil, errors.New("missing job identity in shadow diff")
		}
		if _, exists := result[key]; exists {
			return nil, errors.New("duplicate job identity in shadow diff")
		}
		var value any
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.UseNumber()
		if err := decoder.Decode(&value); err != nil {
			return nil, err
		}
		canonical, err := json.Marshal(value)
		if err != nil {
			return nil, err
		}
		result[key] = sha256.Sum256(canonical)
	}
	return result, nil
}
