package boardpoll

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"math/big"
	"net/url"
	"time"

	"karun.tech/jobagent/internal/policy"
)

// RetryPolicy configures bounded retry scheduling for one run.
type RetryPolicy struct {
	SourceMode  string
	Base        time.Duration
	Maximum     time.Duration
	MaxFailures int
}

// RunLive processes a previously leased board after the caller resolved its
// LIVE policy. authorize must recheck policy at the commit boundary. The
// Retry settings are explicitly supplied by the caller.
func RunLive(ctx context.Context, db *sql.DB, lease Lease, source Source, traceID, companyTier string, interval time.Duration, retry RetryPolicy, authorizeRead func(context.Context) error, authorize func(context.Context, *sql.Tx) error) error {
	if db == nil || lease.BoardID <= 0 || lease.Token == "" || lease.ExpiresAt.IsZero() || !validKey(lease.BoardKey) || (lease.Provider != "greenhouse" && lease.Provider != "ashby") || source == nil || authorizeRead == nil || authorize == nil || interval <= 0 || retry.Base <= 0 || retry.Maximum < retry.Base || retry.MaxFailures <= 0 || (retry.SourceMode != "mock" && retry.SourceMode != "cached" && retry.SourceMode != "live") || traceID == "" || companyTier == "" {
		return errors.New("database, lease, source, authorization, trace, tier and interval are required")
	}
	if !lease.ExpiresAt.After(time.Now()) {
		return ErrLeaseLost
	}
	ctx, cancel := context.WithDeadline(ctx, lease.ExpiresAt)
	defer cancel()
	if err := authorizeRead(ctx); err != nil {
		return err
	}
	started := time.Now().UTC()
	snapshot, err := source.Fetch(ctx, lease.Provider, lease.BoardKey)
	if err != nil {
		return recordFetchFailure(ctx, db, lease, started, traceID, companyTier, retry, "LIVE", err)
	}
	finished := time.Now().UTC()
	return Complete(ctx, db, Completion{Lease: lease, Snapshot: snapshot, StartedAt: started, FinishedAt: finished, NextDue: finished.Add(interval), TraceID: traceID, CompanyTier: companyTier}, authorize)
}

func recordFetchFailure(ctx context.Context, db *sql.DB, lease Lease, started time.Time, traceID, companyTier string, retry RetryPolicy, stepMode string, err error) error {
	finished := time.Now().UTC()
	var provider *ProviderError
	retryClass := "transient"
	var retryAt time.Time
	if errors.As(err, &provider) {
		retryClass = ClassifyProviderError(provider.Status)
		retryAt = provider.RetryAfter
	}
	if errors.Is(err, ErrInvalidBoard) {
		retryClass = "schema"
	}
	if errors.Is(err, policy.ErrCapabilityDenied) || errors.Is(err, policy.ErrSourceUnregistered) || errors.Is(err, policy.ErrGlobalStopped) || errors.Is(err, policy.ErrPolicyChanged) || errors.Is(err, policy.ErrIntakeDenied) {
		retryClass = "access_denied"
	}

	value, randomErr := rand.Int(rand.Reader, big.NewInt(1000000))
	if randomErr != nil {
		return errors.Join(err, randomErr)
	}
	delay, delayErr := RetryDelay(finished, retryAt, lease.ConsecutiveFailures+1, retry.Base, retry.Maximum, float64(value.Int64())/999999)
	if delayErr != nil {
		return errors.Join(err, delayErr)
	}
	failure := Failure{Lease: lease, StartedAt: started, FinishedAt: finished, NextDue: finished.Add(delay), SourceMode: retry.SourceMode, StepMode: stepMode, Outcome: "failed", RetryClass: retryClass, TraceID: traceID, CompanyTier: companyTier, DeadLetter: stepMode == "LIVE" && (lease.ConsecutiveFailures+1 >= retry.MaxFailures || retryClass == "permanent" || retryClass == "access_denied")}
	if stepMode == "LIVE" && (errors.Is(err, ErrDynamicBoard) || provider != nil && (provider.Status == 401 || provider.Status == 403)) {
		host, path := "boards-api.greenhouse.io", "/v1/boards/"+lease.BoardKey+"/jobs"
		if lease.Provider == "ashby" {
			host, path = "api.ashbyhq.com", "/posting-api/job-board/"+lease.BoardKey
		}
		failure.ExceptionURL = (&url.URL{Scheme: "https", Host: host, Path: path}).String()
		failure.ExceptionSource = host
		failure.ExceptionReason = "provider_access_blocked"
		if errors.Is(err, ErrDynamicBoard) {
			failure.ExceptionReason = "dynamic_board"
		}
	}
	if recordErr := RecordFailure(ctx, db, failure); recordErr != nil {
		return errors.Join(err, recordErr)
	}
	return err
}
