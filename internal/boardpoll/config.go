package boardpoll

import (
	"context"
	"errors"
)

// SourceConfig selects exactly one source for a polling run.
type SourceConfig struct {
	Mode          string
	CacheDir      string
	MockURL       string
	AuthorizeLive func(context.Context, string) error
}

// NewSource constructs a selected source. It never falls back to another mode.
func NewSource(config SourceConfig) (Source, error) {
	switch config.Mode {
	case "cached":
		if config.CacheDir == "" {
			return nil, errors.New("cached mode requires cache directory")
		}
		return Cached{Dir: config.CacheDir}, nil
	case "mock":
		if config.MockURL == "" {
			return nil, errors.New("mock mode requires mock URL")
		}
		return Mock{BaseURL: config.MockURL}, nil
	case "live":
		if config.AuthorizeLive == nil {
			return nil, errors.New("live mode requires source authorization")
		}
		return Live{Authorize: config.AuthorizeLive}, nil
	default:
		return nil, errors.New("source mode must be mock, cached, or live")
	}
}
