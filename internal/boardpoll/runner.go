package boardpoll

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// RunLive processes a previously leased board after the caller resolved its
// LIVE policy. authorize must recheck policy at the commit boundary. The
// caller chooses retry handling when Fetch fails.
func RunLive(ctx context.Context, db *sql.DB, lease Lease, source Source, traceID, companyTier string, interval time.Duration, authorizeRead func(context.Context) error, authorize func(context.Context, *sql.Tx) error) error {
	if db == nil || lease.BoardID <= 0 || lease.Token == "" || !validKey(lease.BoardKey) || (lease.Provider != "greenhouse" && lease.Provider != "ashby") || source == nil || authorizeRead == nil || authorize == nil || interval <= 0 || traceID == "" || companyTier == "" {
		return errors.New("database, lease, source, authorization, trace, tier and interval are required")
	}
	if err := authorizeRead(ctx); err != nil {
		return err
	}
	started := time.Now().UTC()
	snapshot, err := source.Fetch(ctx, lease.Provider, lease.BoardKey)
	if err != nil {
		return err
	}
	finished := time.Now().UTC()
	return Complete(ctx, db, Completion{Lease: lease, Snapshot: snapshot, StartedAt: started, FinishedAt: finished, NextDue: finished.Add(interval), TraceID: traceID, CompanyTier: companyTier}, authorize)
}
