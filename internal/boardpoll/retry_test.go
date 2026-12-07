package boardpoll

import (
	"testing"
	"time"
)

func TestRetryAfter(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		value string
		want  time.Time
	}{
		{"120", now.Add(2 * time.Minute)},
		{"Mon, 07 Dec 2026 12:05:00 GMT", now.Add(5 * time.Minute)},
		{"-1", time.Time{}},
		{"invalid", time.Time{}},
		{"Mon, 07 Dec 2026 11:59:00 GMT", time.Time{}},
	} {
		if got := retryAfter(tc.value, now); !got.Equal(tc.want) {
			t.Errorf("%q: got %v want %v", tc.value, got, tc.want)
		}
	}
}

func TestRetryDelay(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	delay, err := RetryDelay(now, now.Add(10*time.Minute), 3, time.Second, time.Minute, 1)
	if err != nil || delay != 10*time.Minute {
		t.Fatalf("provider limit: %s %v", delay, err)
	}
	delay, err = RetryDelay(now, time.Time{}, 100, time.Second, time.Minute, 1)
	if err != nil || delay != time.Minute {
		t.Fatalf("cap: %s %v", delay, err)
	}
	if _, err = RetryDelay(now, time.Time{}, 1, time.Second, time.Minute, 2); err == nil {
		t.Fatal("accepted invalid jitter")
	}
}

func TestClassifyProviderError(t *testing.T) {
	for _, tc := range []struct {
		status int
		want   string
	}{
		{429, "rate_limited"}, {408, "transient"}, {500, "transient"}, {503, "transient"},
		{403, "access_denied"}, {401, "access_denied"}, {404, "permanent"}, {400, "permanent"},
	} {
		if got := ClassifyProviderError(tc.status); got != tc.want {
			t.Errorf("%d: got %q want %q", tc.status, got, tc.want)
		}
	}
}
