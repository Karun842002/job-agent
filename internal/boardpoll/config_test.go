package boardpoll

import (
	"context"
	"testing"
)

func TestNewSourceRequiresExplicitModeAndDependencies(t *testing.T) {
	cases := []struct {
		config SourceConfig
		valid  bool
	}{
		{SourceConfig{}, false}, {SourceConfig{Mode: "unknown"}, false},
		{SourceConfig{Mode: "mock"}, false}, {SourceConfig{Mode: "cached"}, false}, {SourceConfig{Mode: "live"}, false},
		{SourceConfig{Mode: "mock", MockURL: "http://127.0.0.1:1"}, true},
		{SourceConfig{Mode: "cached", CacheDir: t.TempDir()}, true},
		{SourceConfig{Mode: "live", AuthorizeLive: func(context.Context, string) error { return nil }}, true},
	}
	for _, tc := range cases {
		source, err := NewSource(tc.config)
		if (err == nil) != tc.valid || (source != nil) != tc.valid {
			t.Errorf("%q: source=%T error=%v", tc.config.Mode, source, err)
		}
	}
}
