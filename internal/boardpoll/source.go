// Package boardpoll implements bounded access to provider board snapshots.
package boardpoll

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const maxSnapshotBytes = 8 << 20

// Snapshot identifies the origin of a complete, validated provider response.
type Snapshot struct {
	Provider string
	BoardKey string
	Mode     string
	Data     []byte
}

// Source reads a board without making assumptions about its storage backend.
type Source interface {
	Fetch(context.Context, string, string) (Snapshot, error)
}

// Cached reads recorded provider responses from a local directory.
// Paths are constructed only from validated provider and board identifiers.
type Cached struct{ Dir string }

func validKey(key string) bool {
	if key == "" || len(key) > 200 || key == "." || key == ".." {
		return false
	}
	for _, c := range key {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.') {
			return false
		}
	}
	return true
}

// ErrDynamicBoard indicates that a provider returned an HTML page in place of a feed.
var ErrDynamicBoard = errors.New("provider returned HTML instead of a board feed")

// ErrInvalidBoard identifies a malformed or incomplete provider feed.
var ErrInvalidBoard = errors.New("invalid board feed")

func validate(provider, key string, data []byte) error {
	if (provider != "greenhouse" && provider != "ashby") || !validKey(key) {
		return errors.New("invalid board identity")
	}
	if trimmed := strings.TrimSpace(string(data)); strings.HasPrefix(strings.ToLower(trimmed), "<!doctype html") || strings.HasPrefix(strings.ToLower(trimmed), "<html") {
		return ErrDynamicBoard
	}
	var response struct {
		Jobs []json.RawMessage `json:"jobs"`
	}
	if err := json.Unmarshal(data, &response); err != nil || response.Jobs == nil {
		return fmt.Errorf("%w: invalid or incomplete board response", ErrInvalidBoard)
	}
	seen := make(map[string]bool, len(response.Jobs))
	for _, raw := range response.Jobs {
		var job struct {
			Title  string          `json:"title"`
			ID     json.RawMessage `json:"id"`
			JobURL string          `json:"jobUrl"`
		}
		if err := json.Unmarshal(raw, &job); err != nil || strings.TrimSpace(job.Title) == "" {
			return fmt.Errorf("%w: invalid or incomplete job", ErrInvalidBoard)
		}
		var identity string
		if provider == "greenhouse" {
			var item struct {
				ID       int64 `json:"id"`
				Location struct {
					Name string `json:"name"`
				} `json:"location"`
				URL     string `json:"absolute_url"`
				Content string `json:"content"`
			}
			if err := json.Unmarshal(raw, &item); err != nil || item.ID <= 0 {
				return fmt.Errorf("%w: invalid greenhouse job identity", ErrInvalidBoard)
			}
			identity = fmt.Sprint(item.ID)
		}
		if provider == "ashby" {
			var item struct {
				ID          string `json:"id"`
				Location    string `json:"location"`
				URL         string `json:"jobUrl"`
				Description string `json:"descriptionPlain"`
				HTML        string `json:"descriptionHtml"`
				Listed      *bool  `json:"isListed"`
			}
			if err := json.Unmarshal(raw, &item); err != nil || item.Listed == nil {
				return fmt.Errorf("%w: invalid ashby listing", ErrInvalidBoard)
			}
			if !*item.Listed {
				continue
			}
			identity = strings.TrimSpace(item.ID)
			if identity == "" {
				identity = strings.TrimSpace(item.URL)
			}
		}
		if identity == "" || seen[identity] {
			return fmt.Errorf("%w: missing or duplicate job identity", ErrInvalidBoard)
		}
		seen[identity] = true
	}
	return nil
}

func (s Cached) Fetch(ctx context.Context, provider, key string) (Snapshot, error) {
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	if (provider != "greenhouse" && provider != "ashby") || !validKey(key) {
		return Snapshot{}, errors.New("invalid board identity")
	}
	file, err := os.Open(filepath.Join(s.Dir, provider, key+".json"))
	if err != nil {
		return Snapshot{}, fmt.Errorf("open cached snapshot: %w", err)
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxSnapshotBytes+1))
	if err != nil {
		return Snapshot{}, err
	}
	if len(data) > maxSnapshotBytes {
		return Snapshot{}, errors.New("snapshot exceeds size limit")
	}
	if err := validate(provider, key, data); err != nil {
		return Snapshot{}, err
	}
	return Snapshot{Provider: provider, BoardKey: key, Mode: "cached", Data: data}, nil
}

// Mock reads a local fixture server with the same endpoint shapes as providers.
// Its endpoint must be supplied by the caller and is intended for local use.
type Mock struct {
	BaseURL string
}

func (s Mock) Fetch(ctx context.Context, provider, key string) (Snapshot, error) {
	if (provider != "greenhouse" && provider != "ashby") || !validKey(key) {
		return Snapshot{}, errors.New("invalid board identity")
	}
	base, err := url.Parse(s.BaseURL)
	if err != nil || base.Scheme != "http" || (base.Hostname() != "127.0.0.1" && base.Hostname() != "localhost" && base.Hostname() != "::1") || base.User != nil {
		return Snapshot{}, errors.New("mock URL must be loopback HTTP")
	}
	path := "/v1/boards/" + key + "/jobs"
	if provider == "ashby" {
		path = "/posting-api/job-board/" + key
	}
	base.Path = strings.TrimRight(base.Path, "/") + path
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, base.String(), nil)
	if err != nil {
		return Snapshot{}, err
	}
	client := &http.Client{Transport: &http.Transport{Proxy: nil}, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(request)
	if err != nil {
		return Snapshot{}, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return Snapshot{}, &ProviderError{Status: response.StatusCode, RetryAfter: retryAfter(response.Header.Get("Retry-After"), time.Now())}
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxSnapshotBytes+1))
	if err != nil {
		return Snapshot{}, err
	}
	if len(data) > maxSnapshotBytes {
		return Snapshot{}, errors.New("snapshot exceeds size limit")
	}
	if err := validate(provider, key, data); err != nil {
		return Snapshot{}, err
	}
	return Snapshot{Provider: provider, BoardKey: key, Mode: "mock", Data: data}, nil
}
