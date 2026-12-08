// Package monitor evaluates persisted discovery history without external calls.
package monitor

import (
	"strconv"
	"time"
)

// Run summarizes the latest invocation of a scheduled command.
type Run struct {
	Job      string
	Started  time.Time
	Finished *time.Time
	Outcome  string
}

// Board summarizes live poll history and current schedule for one board.
type Board struct {
	ID              int64
	Due             time.Time
	ScheduledSince  time.Time
	Cadence         time.Duration
	LastLive        *time.Time
	Failures        int
	LastClass       string
	UnexpectedEmpty bool
	CoverageDrop    bool
}

// Config supplies operator-controlled alert thresholds.
type Config struct {
	Now                     time.Time
	CronMaxAge, BoardMaxAge time.Duration
	CronInterval            time.Duration
	FailureThreshold        int
}

// Finding describes an actionable condition.
type Finding struct {
	Fingerprint string `json:"fingerprint"`
	Reason      string `json:"reason"`
	Subject     string `json:"subject"`
	Owner       string `json:"owner"`
	Action      string `json:"action"`
	Runbook     string `json:"runbook"`
	MissedRuns  int64  `json:"missed_runs,omitempty"`
}

// Evaluate returns current findings from a frozen history snapshot.
func Evaluate(cfg Config, runs []Run, boards []Board) []Finding {
	findings := make([]Finding, 0)
	for _, job := range []string{"discover-companies", "poll-boards"} {
		var latest *Run
		for i := range runs {
			if runs[i].Job == job && (latest == nil || runs[i].Started.After(latest.Started)) {
				latest = &runs[i]
			}
		}
		var success *Run
		for i := range runs {
			if runs[i].Job == job && runs[i].Outcome == "SUCCESS" && (success == nil || runs[i].Started.After(success.Started)) {
				success = &runs[i]
			}
		}
		if latest != nil && (success == nil || cfg.Now.Sub(success.Started) > cfg.CronMaxAge) {
			findings = append(findings, Finding{Fingerprint: "cron_stale_success:" + job, Reason: "stale_success", Subject: job, Owner: "operator", Action: "Inspect recent failed runs", Runbook: "docs/CRON.md"})
		}
		if latest == nil || cfg.Now.Sub(latest.Started) > cfg.CronMaxAge {
			missed := int64(0)
			if latest != nil && cfg.CronInterval > 0 {
				missed = int64(cfg.Now.Sub(latest.Started)/cfg.CronInterval) - 1
				if missed < 0 {
					missed = 0
				}
			}
			findings = append(findings, Finding{Fingerprint: "cron_missing:" + job, Reason: "missing_cron", Subject: job, Owner: "operator", Action: "Check cron service and command history", Runbook: "docs/CRON.md", MissedRuns: missed})
		} else if latest.Outcome == "RUNNING" && latest.Finished == nil && cfg.Now.Sub(latest.Started) > cfg.CronMaxAge/2 {
			findings = append(findings, Finding{Fingerprint: "cron_stuck:" + job, Reason: "stuck_run", Subject: job, Owner: "operator", Action: "Inspect the running command and host", Runbook: "docs/CRON.md"})
		}
	}
	for _, board := range boards {
		subject := strconv.FormatInt(board.ID, 10)
		maxAge := cfg.BoardMaxAge
		if board.Cadence > time.Duration(1<<63-1)/2 {
			maxAge = time.Duration(1<<63 - 1)
		} else if board.Cadence > 0 && board.Cadence*2 > maxAge {
			maxAge = board.Cadence * 2
		}
		firstDue := board.ScheduledSince
		if firstDue.IsZero() {
			firstDue = board.Due
		}
		if (board.LastLive != nil && cfg.Now.Sub(*board.LastLive) > maxAge) || (board.LastLive == nil && firstDue.Before(cfg.Now.Add(-maxAge))) {
			findings = append(findings, Finding{Fingerprint: "board_stale:" + subject, Reason: "stale_board", Subject: subject, Owner: "operator", Action: "Inspect board permissions and poll history", Runbook: "docs/CRON.md"})
		}
		if board.Failures >= cfg.FailureThreshold {
			findings = append(findings, Finding{Fingerprint: "board_failures:" + subject, Reason: "consecutive_failures", Subject: subject, Owner: "operator", Action: "Review provider failures and retry schedule", Runbook: "docs/CRON.md"})
		}
		if board.Failures >= cfg.FailureThreshold && (board.LastClass == "rate_limited" || board.LastClass == "schema") {
			findings = append(findings, Finding{Fingerprint: "board_" + board.LastClass + ":" + subject, Reason: board.LastClass, Subject: subject, Owner: "operator", Action: "Inspect provider responses and adapter compatibility", Runbook: "docs/CRON.md"})
		}
		if board.CoverageDrop && !board.UnexpectedEmpty {
			findings = append(findings, Finding{Fingerprint: "board_coverage:" + subject, Reason: "coverage_drop", Subject: subject, Owner: "operator", Action: "Compare recent board snapshots for missing listings", Runbook: "docs/CRON.md"})
		}
		if board.UnexpectedEmpty {
			findings = append(findings, Finding{Fingerprint: "board_empty:" + subject, Reason: "unexpected_empty", Subject: subject, Owner: "operator", Action: "Compare the latest complete board with earlier snapshots", Runbook: "docs/CRON.md"})
		}

	}
	return findings
}
