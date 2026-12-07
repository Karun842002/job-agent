// Command cron-wrapper records the lifecycle of a scheduled child command.
package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"karun.tech/jobagent/internal/cronrun"
)

func main() { os.Exit(run(os.Args[1:])) }

func run(args []string) int {
	flags := flag.NewFlagSet("cron-wrapper", flag.ContinueOnError)
	job := flags.String("job", "", "scheduled job name")
	logPath := flags.String("log", "", "owner-only JSONL log path")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	command := flags.Args()
	dsn := os.Getenv("DATABASE_URL")
	if *job == "" || *logPath == "" || len(command) == 0 || dsn == "" {
		fmt.Fprintln(os.Stderr, "job, log, DATABASE_URL and child command are required")
		return 2
	}
	host, err := os.Hostname()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	var token [16]byte
	if _, err = rand.Read(token[:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	id := hex.EncodeToString(token[:])
	now := time.Now().UTC()
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer db.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	run := cronrun.Run{ID: id, Job: *job, Host: host, TraceID: id, DueAt: now, StartedAt: now}
	code, err := cronrun.Execute(ctx, db, run, *logPath, command[0], command[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "cron history:", err)
		if code == 0 {
			return 1
		}
	}
	return code
}
