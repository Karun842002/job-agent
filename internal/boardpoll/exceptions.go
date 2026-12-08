package boardpoll

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
)

// QueueBrowserException records a hard case for separate, authorized triage.
// It does not invoke a browser or change the board's source permissions.
func QueueBrowserException(ctx context.Context, tx *sql.Tx, boardID int64, target, source, reason string) error {
	if tx == nil || boardID <= 0 || strings.TrimSpace(target) == "" || strings.TrimSpace(source) == "" || strings.TrimSpace(reason) == "" {
		return errors.New("board, URL, source and reason are required")
	}
	var boardExists bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM ats_boards WHERE id=$1)`, boardID).Scan(&boardExists); err != nil {
		return err
	}
	if !boardExists {
		return errors.New("board not found")
	}
	hash := sha256.Sum256([]byte(strconv.FormatInt(boardID, 10) + "\x00" + target + "\x00" + source + "\x00" + reason))
	_, err := tx.ExecContext(ctx, `INSERT INTO poll_browser_exceptions(board_id,url,source,reason,fingerprint) VALUES($1,$2,$3,$4,$5) ON CONFLICT (fingerprint) WHERE resolved_at IS NULL DO NOTHING`, boardID, target, source, reason, hex.EncodeToString(hash[:]))
	return err
}
