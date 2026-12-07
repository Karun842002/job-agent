package boardpoll

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// DeadLetter describes a board that requires operator review.
type DeadLetter struct {
	BoardID        int64     `json:"board_id"`
	Provider       string    `json:"provider"`
	BoardKey       string    `json:"board_key"`
	Failures       int       `json:"consecutive_failures"`
	DeadLetteredAt time.Time `json:"dead_lettered_at"`
	LastOutcome    string    `json:"last_outcome"`
	LastRetryClass string    `json:"last_retry_class"`
}

// ListDeadLetters returns a bounded page ordered by board ID.
func ListDeadLetters(ctx context.Context, db *sql.DB, after int64) ([]DeadLetter, error) {
	if db == nil || after < 0 {
		return nil, errors.New("invalid dead-letter query")
	}
	rows, err := db.QueryContext(ctx, `SELECT b.id,b.provider,b.board_key,s.consecutive_failures,s.dead_lettered_at,COALESCE(r.outcome,''),COALESCE(r.retry_class,'') FROM board_poll_schedule s JOIN ats_boards b ON b.id=s.board_id LEFT JOIN LATERAL (SELECT outcome,retry_class FROM board_poll_runs WHERE board_id=b.id ORDER BY id DESC LIMIT 1) r ON true WHERE s.dead_lettered_at IS NOT NULL AND b.id>$1 ORDER BY b.id LIMIT 100`, after)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]DeadLetter, 0)
	for rows.Next() {
		var item DeadLetter
		if err := rows.Scan(&item.BoardID, &item.Provider, &item.BoardKey, &item.Failures, &item.DeadLetteredAt, &item.LastOutcome, &item.LastRetryClass); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}
