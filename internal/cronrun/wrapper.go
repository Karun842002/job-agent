package cronrun

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"time"
)

type logEvent struct {
	RunID      string    `json:"run_id"`
	Job        string    `json:"job"`
	Event      string    `json:"event"`
	At         time.Time `json:"at"`
	DurationMS int64     `json:"duration_ms,omitempty"`
	ExitCode   *int      `json:"exit_code,omitempty"`
}

// Execute records a run and invokes the child process. JSONL is opened with
// owner-only permissions; the caller chooses the destination and command.
func Execute(ctx context.Context, db *sql.DB, run Run, logPath, program string, args []string) (int, error) {
	if logPath == "" || program == "" {
		return 1, errors.New("log path and program are required")
	}
	file, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return 1, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return 1, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return 1, errors.New("cron log must be an owner-only regular file")
	}
	if err = Start(ctx, db, run); err != nil {
		return 1, err
	}
	encoder := json.NewEncoder(file)
	if err = encoder.Encode(logEvent{RunID: run.ID, Job: run.Job, Event: "started", At: run.StartedAt}); err != nil {
		return 1, fmt.Errorf("write cron start: %w", err)
	}
	command := exec.CommandContext(ctx, program, args...)
	command.Stdout = os.Stdout
	command.Stderr = os.Stderr
	commandErr := command.Run()
	finished := time.Now().UTC()
	code := 0
	outcome, errorClass := "SUCCESS", ""
	if commandErr != nil {
		code = 1
		outcome = "FAILED"
		errorClass = "start_failed"
		var exit *exec.ExitError
		if errors.As(commandErr, &exit) {
			code = exit.ExitCode()
			if code < 0 {
				code = 1
			}
			errorClass = "exit_nonzero"
		}
	}
	// Finish uses a fresh context so cancellation of the child cannot suppress history.
	finishCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	dbErr := Finish(finishCtx, db, run.ID, finished, outcome, errorClass)
	logErr := encoder.Encode(logEvent{RunID: run.ID, Job: run.Job, Event: "finished", At: finished, DurationMS: finished.Sub(run.StartedAt).Milliseconds(), ExitCode: &code})
	if dbErr != nil || logErr != nil {
		return code, errors.Join(dbErr, logErr)
	}
	return code, nil
}
