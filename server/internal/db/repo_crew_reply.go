package db

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// FindToolCallBlock returns the tool_call block with callID and toolName in threadID (TON-349:
// a captain's ton618_crew_reply record). found is false when there is no such block.
func (d *DB) FindToolCallBlock(ctx context.Context, threadID, callID, toolName string) (protocol.ChatBlock, bool, error) {
	if strings.TrimSpace(threadID) == "" || strings.TrimSpace(callID) == "" {
		return protocol.ChatBlock{}, false, nil
	}
	row := d.pool.QueryRow(ctx, `
		SELECT id, thread_id, turn_id, kind, seq, payload, created_at, updated_at
		FROM thread_blocks
		WHERE thread_id = $1 AND kind = 'tool_call' AND payload->>'callId' = $2 AND payload->>'toolName' = $3
		ORDER BY seq DESC
		LIMIT 1
	`, threadID, callID, toolName)
	b, err := scanOneBlock(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return protocol.ChatBlock{}, false, nil
	}
	if err != nil {
		return protocol.ChatBlock{}, false, err
	}
	return b, true, nil
}

func scanOneBlock(row pgx.Row) (protocol.ChatBlock, error) {
	var (
		id, threadID, kind string
		turnID             *string
		seq                int64
		raw                []byte
		created, updated   time.Time
	)
	if err := row.Scan(&id, &threadID, &turnID, &kind, &seq, &raw, &created, &updated); err != nil {
		return protocol.ChatBlock{}, err
	}
	return decodeChatBlock(id, threadID, derefString(turnID), kind, seq, raw, created, updated), nil
}

// FindSteerMessage is the text and attachments of the steer steerID that reached turnID in
// threadID (its turn_steered event), with inline images compacted to attachment URLs.
func (d *DB) FindSteerMessage(ctx context.Context, threadID, turnID, steerID string) (string, []protocol.TurnAttachment, bool) {
	var raw []byte
	err := d.pool.QueryRow(ctx, `
		SELECT payload FROM thread_events
		WHERE thread_id = $1 AND turn_id = $2 AND event_type = 'turn_steered' AND payload->>'steerId' = $3
		ORDER BY seq DESC LIMIT 1
	`, threadID, turnID, steerID).Scan(&raw)
	if err != nil {
		return "", nil, false
	}
	var ev struct {
		Text        string                    `json:"text"`
		SteerText   string                    `json:"steerText"`
		Attachments []protocol.TurnAttachment `json:"attachments"`
	}
	if json.Unmarshal(raw, &ev) != nil {
		return "", nil, false
	}
	text := strings.TrimSpace(ev.SteerText)
	if text == "" {
		text = strings.TrimSpace(ev.Text)
	}
	CompactAttachmentRefs(threadID, ev.Attachments)
	return text, ev.Attachments, true
}

// CompactAttachmentRefs replaces inline image data with the thread's attachment URL and drops
// large non-image payloads, as the thread detail read does.
func CompactAttachmentRefs(threadID string, atts []protocol.TurnAttachment) {
	compactAttachmentList(threadID, atts)
}

// SteerWasCancelled reports whether steerID was withdrawn from turnID before the harness took it
// (a steer_cancelled event), so a reply that will never arrive stops reading as pending.
func (d *DB) SteerWasCancelled(ctx context.Context, threadID, turnID, steerID string) bool {
	var n int
	err := d.pool.QueryRow(ctx, `
		SELECT count(*) FROM thread_events
		WHERE thread_id = $1 AND turn_id = $2 AND event_type = 'steer_cancelled' AND payload->>'steerId' = $3
	`, threadID, turnID, steerID).Scan(&n)
	return err == nil && n > 0
}
