package main

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strconv"
	"time"

	"karun.tech/jobagent/internal/monitor"
)

func monitorDiscovery(ctx context.Context) error {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		return errors.New("DATABASE_URL is required")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return err
	}
	defer db.Close()
	cronInterval, err := monitorDuration("MONITOR_CRON_INTERVAL", 10*time.Minute)
	if err != nil {
		return err
	}
	cronAge, err := monitorDuration("MONITOR_CRON_MAX_AGE", 30*time.Minute)
	if err != nil {
		return err
	}
	boardAge, err := monitorDuration("MONITOR_BOARD_MAX_AGE", 2*time.Hour)
	if err != nil {
		return err
	}
	cooldown, err := monitorDuration("MONITOR_ALERT_COOLDOWN", time.Hour)
	if err != nil {
		return err
	}
	threshold := 3
	if value := os.Getenv("MONITOR_FAILURE_THRESHOLD"); value != "" {
		threshold, err = strconv.Atoi(value)
		if err != nil || threshold <= 0 {
			return errors.New("MONITOR_FAILURE_THRESHOLD must be a positive integer")
		}
	}
	runs, boards, err := monitor.Load(ctx, db)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	findings := monitor.Evaluate(monitor.Config{Now: now, CronMaxAge: cronAge, BoardMaxAge: boardAge, CronInterval: cronInterval, FailureThreshold: threshold}, runs, boards)
	if _, err = monitor.Persist(ctx, db, now, cooldown, findings); err != nil {
		return err
	}
	return monitor.Drain(ctx, db, os.Stdout)
}

func monitorDuration(name string, fallback time.Duration) (time.Duration, error) {
	value := os.Getenv(name)
	if value == "" {
		return fallback, nil
	}
	duration, err := time.ParseDuration(value)
	if err != nil || duration <= 0 {
		return 0, errors.New(name + " must be a positive duration")
	}
	return duration, nil
}
