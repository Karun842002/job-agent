package monitor

import (
	"testing"
	"time"
)

func TestEvaluateMissingStaleAndHealthy(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	cfg := Config{Now: now, CronMaxAge: 30 * time.Minute, BoardMaxAge: 2 * time.Hour, FailureThreshold: 3}
	live := now.Add(-3 * time.Hour)
	findings := Evaluate(cfg, nil, []Board{{ID: 3, Due: now, LastLive: &live, Failures: 3}})
	if len(findings) != 4 {
		t.Fatalf("expected missing cron, stale board and failures: %+v", findings)
	}
	recent := now.Add(-time.Minute)
	runs := []Run{{Job: "discover-companies", Started: recent, Outcome: "SUCCESS"}, {Job: "poll-boards", Started: recent, Outcome: "SUCCESS"}}
	if got := Evaluate(cfg, runs, []Board{{ID: 3, Due: now, LastLive: &recent}}); len(got) != 0 {
		t.Fatalf("healthy: %+v", got)
	}
}

func TestEvaluateProviderAnomalies(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	cfg := Config{Now: now, CronMaxAge: 30 * time.Minute, BoardMaxAge: 2 * time.Hour, FailureThreshold: 3}
	runs := []Run{{Job: "discover-companies", Started: now, Outcome: "SUCCESS"}, {Job: "poll-boards", Started: now, Outcome: "SUCCESS"}}
	findings := Evaluate(cfg, runs, []Board{{ID: 1, Due: now, LastLive: &now, Failures: 3, LastClass: "rate_limited"}, {ID: 2, Due: now, LastLive: &now, Failures: 3, LastClass: "schema"}, {ID: 3, Due: now, LastLive: &now, UnexpectedEmpty: true}})
	seen := map[string]bool{}
	for _, finding := range findings {
		seen[finding.Reason] = true
	}
	for _, reason := range []string{"rate_limited", "schema", "unexpected_empty"} {
		if !seen[reason] {
			t.Errorf("missing %s: %+v", reason, findings)
		}
	}
}

func TestLongCadenceDoesNotTriggerPrematureStaleness(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	last := now.Add(-3 * time.Hour)
	cfg := Config{Now: now, CronMaxAge: time.Hour, BoardMaxAge: 2 * time.Hour, FailureThreshold: 3}
	runs := []Run{{Job: "discover-companies", Started: now, Outcome: "SUCCESS"}, {Job: "poll-boards", Started: now, Outcome: "SUCCESS"}}
	got := Evaluate(cfg, runs, []Board{{ID: 1, Due: now.Add(21 * time.Hour), LastLive: &last, Cadence: 24 * time.Hour}})
	if len(got) != 0 {
		t.Fatalf("unexpected alert: %+v", got)
	}
}

func TestMissedCronCount(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	cfg := Config{Now: now, CronMaxAge: 30 * time.Minute, BoardMaxAge: time.Hour, CronInterval: 10 * time.Minute, FailureThreshold: 3}
	findings := Evaluate(cfg, []Run{{Job: "poll-boards", Started: now.Add(-time.Hour), Outcome: "SUCCESS"}}, nil)
	for _, finding := range findings {
		if finding.Fingerprint == "cron_missing:poll-boards" {
			if finding.MissedRuns != 5 {
				t.Fatalf("missed=%d", finding.MissedRuns)
			}
			return
		}
	}
	t.Fatal("missing poll alert not found")
}
