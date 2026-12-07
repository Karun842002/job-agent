package boardpoll

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// ProviderError retains the HTTP status and requested retry time for scheduling.
type ProviderError struct {
	Status     int
	RetryAfter time.Time
}

func (e *ProviderError) Error() string { return fmt.Sprintf("provider returned status %d", e.Status) }

func retryAfter(value string, now time.Time) time.Time {
	value = strings.TrimSpace(value)
	if seconds, err := strconv.ParseInt(value, 10, 32); err == nil && seconds >= 0 {
		return now.Add(time.Duration(seconds) * time.Second)
	}
	at, err := http.ParseTime(value)
	if err != nil || at.Before(now) {
		return time.Time{}
	}
	return at
}

// RetryDelay returns exponential backoff with jitter and honors a later provider
// retry time. jitter must be in [0, 1] and is supplied by the caller.
func RetryDelay(now, providerTime time.Time, failures int, base, maximum time.Duration, jitter float64) (time.Duration, error) {
	if failures < 1 || base <= 0 || maximum < base || jitter < 0 || jitter > 1 || math.IsNaN(jitter) {
		return 0, errors.New("invalid retry parameters")
	}
	delay := base
	for i := 1; i < failures && delay < maximum; i++ {
		if delay > maximum/2 {
			delay = maximum
		} else {
			delay *= 2
		}
	}
	delay = time.Duration(float64(delay) * (0.5 + jitter*0.5))
	if providerTime.After(now) && providerTime.Sub(now) > delay {
		delay = providerTime.Sub(now)
	}
	return delay, nil
}
