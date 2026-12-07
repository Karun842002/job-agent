package boardpoll

import (
	"context"
	"errors"
	"net/url"
	"time"

	"karun.tech/jobagent/internal/platform/httpclient"
)

// Live uses the existing bounded HTTPS client and requires a per-request policy check.
type Live struct {
	Authorize func(context.Context, string) error
}

func (s Live) Fetch(ctx context.Context, provider, key string) (Snapshot, error) {
	if !validKey(key) || s.Authorize == nil {
		return Snapshot{}, errors.New("board identity and authorization are required")
	}
	var host, path string
	switch provider {
	case "greenhouse":
		host, path = "boards-api.greenhouse.io", "/v1/boards/"+key+"/jobs"
	case "ashby":
		host, path = "api.ashbyhq.com", "/posting-api/job-board/"+key
	default:
		return Snapshot{}, errors.New("unsupported provider")
	}
	client, err := httpclient.New([]string{host}, s.Authorize)
	if err != nil {
		return Snapshot{}, err
	}
	defer client.Close()
	target := &url.URL{Scheme: "https", Host: host, Path: path}
	query := target.Query()
	if provider == "greenhouse" {
		query.Set("content", "true")
	}
	if provider == "ashby" {
		query.Set("includeCompensation", "true")
	}
	target.RawQuery = query.Encode()
	status, data, headers, err := client.GetWithHeaders(ctx, target.String())
	if err != nil {
		return Snapshot{}, err
	}
	if status != 200 {
		return Snapshot{}, &ProviderError{Status: status, RetryAfter: retryAfter(headers.Get("Retry-After"), time.Now())}
	}
	if err := validate(provider, key, data); err != nil {
		return Snapshot{}, err
	}
	return Snapshot{Provider: provider, BoardKey: key, Mode: "live", Data: data}, nil
}
