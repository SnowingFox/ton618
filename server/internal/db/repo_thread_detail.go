package db

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// ThreadDetailOptions configures windowed turn loading and inline attachment compaction.
type ThreadDetailOptions struct {
	LimitTurns         int
	CompactAttachments bool
	// IncludeTasks fills the top-level Tasks list. It repeats the task carried by every
	// task block (often the bulk of a large window), so callers that read blocks skip it.
	IncludeTasks bool
	// IncludeOpen fills OpenBlocks, TotalBlocks and TotalTasks, for a caller that shows only the last turns.
	IncludeOpen bool
	// ShortOutput leaves out what a page shows only when somebody opens a step (ShortenToolCalls).
	ShortOutput bool
}

const (
	inlineAttachmentCompactThreshold = 4096
	defaultHistoryPageLimit          = 12
	maxHistoryPageLimit              = 50
)

// GetThreadDetail hydrates a thread alongside all its turns (with attached usage & steers) and blocks.
func (d *DB) GetThreadDetail(ctx context.Context, threadID string) (protocol.ThreadDetail, error) {
	return d.GetThreadDetailWindow(ctx, threadID, ThreadDetailOptions{IncludeTasks: true})
}

// GetThreadDetailWindow hydrates a thread with optional tail-window turn paging and
// lazy image attachment compaction while keeping full-thread usage totals and latestSeq intact.
//
// The result is the thread at one moment, latestSeq included: a page that asks for the events after
// it gets every word exactly once.
func (d *DB) GetThreadDetailWindow(ctx context.Context, threadID string, opts ThreadDetailOptions) (protocol.ThreadDetail, error) {
	var out protocol.ThreadDetail
	read := func(tx pgx.Tx) (err error) {
		out, err = threadDetailWindow(ctx, tx, threadID, opts)
		return err
	}
	err := d.readAtOneMoment(ctx, read)
	if err == nil {
		d.keepCutShortTurns(ctx, out.Turns)
	}
	if err != nil {
		return protocol.ThreadDetail{}, err
	}
	if opts.CompactAttachments {
		compactInlineAttachments(threadID, out.Turns, out.Blocks)
	}
	if opts.ShortOutput {
		ShortenToolCalls(out.Blocks)
	}
	if opts.IncludeTasks {
		for _, b := range out.Blocks {
			if b.Kind == protocol.BlockKindTask && b.Task != nil {
				out.Tasks = append(out.Tasks, *b.Task)
			}
		}
	}
	out.BtwEntries, _ = d.ListBtwEntries(ctx, threadID)
	return out, nil
}

func threadDetailWindow(ctx context.Context, q rowQuerier, threadID string, opts ThreadDetailOptions) (protocol.ThreadDetail, error) {
	thread, err := getThread(ctx, q, threadID)
	if err != nil {
		return protocol.ThreadDetail{}, err
	}
	out := protocol.ThreadDetail{Thread: thread}
	windowed := opts.LimitTurns > 0
	if windowed {
		if err := q.QueryRow(ctx, `SELECT COUNT(*) FROM turns WHERE thread_id = $1`, threadID).Scan(&out.TotalTurns); err != nil {
			return out, fmt.Errorf("count thread turns: %w", err)
		}
		out.Turns, err = listTurnsTail(ctx, q, threadID, opts.LimitTurns)
	} else {
		out.Turns, err = listTurns(ctx, q, threadID)
		out.TotalTurns = len(out.Turns)
	}
	if err != nil {
		return out, err
	}
	out.HasMoreTurns = out.TotalTurns > len(out.Turns)
	if len(out.Turns) > 0 {
		out.OldestTurnIndex = out.Turns[0].TurnIndex
	}
	turnIDs := turnIDsFromRecords(out.Turns)
	usages, err := listTurnUsageForTurns(ctx, q, threadID, turnIDs)
	if err != nil {
		return out, err
	}
	steerEvents, err := listTurnSteerEventsForTurns(ctx, q, threadID, turnIDs)
	if err != nil {
		return out, err
	}
	if windowed {
		out.Blocks, err = listBlocksForTurns(ctx, q, threadID, turnIDs, true)
	} else {
		out.Blocks, err = listBlocks(ctx, q, threadID)
	}
	if err != nil {
		return out, err
	}
	if windowed {
		if out.UsageTotals, err = getThreadUsageSummary(ctx, q, threadID, thread, out.TotalTurns); err != nil {
			return out, err
		}
	}
	if opts.IncludeOpen {
		if err := addOpenBlocks(ctx, q, &out); err != nil {
			return out, err
		}
	}
	if out.LatestSeq, err = getThreadLatestSeq(ctx, q, threadID, thread.LastSeq); err != nil {
		return out, err
	}
	stored := len(out.Blocks)
	if out.Blocks, err = withUnstoredEvents(ctx, q, out.Turns, out.Blocks); err != nil {
		return out, err
	}
	attachTurnUsageAndSteers(out.Turns, usages, steerEvents)
	out.Blocks = synthesizeSteerBlocks(threadID, out.Blocks, steerEvents)
	if opts.IncludeOpen {
		out.TotalBlocks += len(out.Blocks) - stored // Some of these turns' blocks are only in the event log yet.
	}
	return out, nil
}

// ListThreadHistoryPage returns an older slice of turns (turn_index < beforeTurnIndex)
// and their blocks in chronological ascending order for top-scroll backfill.
func (d *DB) ListThreadHistoryPage(ctx context.Context, threadID string, beforeTurnIndex, limit int, compactAttachments bool) (protocol.ThreadHistoryPage, error) {
	if limit <= 0 {
		limit = defaultHistoryPageLimit
	} else if limit > maxHistoryPageLimit {
		limit = maxHistoryPageLimit
	}

	var out protocol.ThreadHistoryPage
	read := func(tx pgx.Tx) (err error) {
		out, err = threadHistoryPage(ctx, tx, threadID, beforeTurnIndex, limit, compactAttachments)
		return err
	}
	err := d.readAtOneMoment(ctx, read)
	if err == nil {
		d.keepCutShortTurns(ctx, out.Turns)
	}
	return out, err
}

// readAtOneMoment runs fn on one snapshot of the database.
func (d *DB) readAtOneMoment(ctx context.Context, fn func(pgx.Tx) error) error {
	return pgx.BeginTxFunc(ctx, d.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, fn)
}

func threadHistoryPage(ctx context.Context, q rowQuerier, threadID string, beforeTurnIndex, limit int, compactAttachments bool) (protocol.ThreadHistoryPage, error) {
	var totalTurns int
	if err := q.QueryRow(ctx, `SELECT COUNT(*) FROM turns WHERE thread_id = $1`, threadID).Scan(&totalTurns); err != nil {
		return protocol.ThreadHistoryPage{}, fmt.Errorf("count thread turns: %w", err)
	}

	turns, err := listTurnsBefore(ctx, q, threadID, beforeTurnIndex, limit)
	if err != nil {
		return protocol.ThreadHistoryPage{}, err
	}
	if len(turns) == 0 {
		return protocol.ThreadHistoryPage{
			Turns:           []protocol.TurnRecord{},
			Blocks:          []protocol.ChatBlock{},
			TotalTurns:      totalTurns,
			HasMoreTurns:    false,
			OldestTurnIndex: 0,
		}, nil
	}

	turnIDs := turnIDsFromRecords(turns)
	usages, err := listTurnUsageForTurns(ctx, q, threadID, turnIDs)
	if err != nil {
		return protocol.ThreadHistoryPage{}, err
	}
	steerEvents, _ := listTurnSteerEventsForTurns(ctx, q, threadID, turnIDs)
	blocks, err := listBlocksForTurns(ctx, q, threadID, turnIDs, false)
	if err != nil {
		return protocol.ThreadHistoryPage{}, err
	}
	if blocks, err = withUnstoredEvents(ctx, q, turns, blocks); err != nil {
		return protocol.ThreadHistoryPage{}, err
	}

	attachTurnUsageAndSteers(turns, usages, steerEvents)
	blocks = synthesizeSteerBlocks(threadID, blocks, steerEvents)
	if compactAttachments {
		compactInlineAttachments(threadID, turns, blocks)
	}

	oldestTurnIndex := turns[0].TurnIndex
	var hasMore bool
	if err := q.QueryRow(ctx, `
		SELECT EXISTS(SELECT 1 FROM turns WHERE thread_id = $1 AND turn_index < $2)
	`, threadID, oldestTurnIndex).Scan(&hasMore); err != nil {
		return protocol.ThreadHistoryPage{}, fmt.Errorf("check more thread turns: %w", err)
	}

	return protocol.ThreadHistoryPage{
		Turns:           turns,
		Blocks:          blocks,
		TotalTurns:      totalTurns,
		HasMoreTurns:    hasMore,
		OldestTurnIndex: oldestTurnIndex,
	}, nil
}

// GetThreadAttachmentDataURL retrieves the original inline data URL and MIME type for a single
// attachment stored on a turn or steer block within threadID.
func (d *DB) GetThreadAttachmentDataURL(ctx context.Context, threadID, attachmentID string) (string, string, error) {
	if strings.TrimSpace(threadID) == "" || strings.TrimSpace(attachmentID) == "" {
		return "", "", ErrNotFound
	}

	var dataURL, mediaType string
	err := d.pool.QueryRow(ctx, `
		SELECT COALESCE(elem->>'dataUrl', ''), COALESCE(elem->>'mimeType', '')
		FROM turns t,
		     jsonb_array_elements(CASE WHEN jsonb_typeof(t.attachments) = 'array' THEN t.attachments ELSE '[]'::jsonb END) AS elem
		WHERE t.thread_id = $1
		  AND elem->>'id' = $2
		  AND COALESCE(elem->>'dataUrl', '') <> ''
		LIMIT 1
	`, threadID, attachmentID).Scan(&dataURL, &mediaType)
	if err == nil {
		return dataURL, mediaType, nil
	}
	if err != pgx.ErrNoRows {
		return "", "", fmt.Errorf("query turn attachment: %w", err)
	}

	err = d.pool.QueryRow(ctx, `
		SELECT COALESCE(elem->>'dataUrl', ''), COALESCE(elem->>'mimeType', '')
		FROM thread_blocks tb,
		     jsonb_array_elements(CASE WHEN jsonb_typeof(tb.payload->'attachments') = 'array' THEN tb.payload->'attachments' ELSE '[]'::jsonb END) AS elem
		WHERE tb.thread_id = $1
		  AND tb.kind = 'steer'
		  AND elem->>'id' = $2
		  AND COALESCE(elem->>'dataUrl', '') <> ''
		LIMIT 1
	`, threadID, attachmentID).Scan(&dataURL, &mediaType)
	if err == nil {
		return dataURL, mediaType, nil
	}
	if err != pgx.ErrNoRows {
		return "", "", fmt.Errorf("query steer block attachment: %w", err)
	}

	err = d.pool.QueryRow(ctx, `
		SELECT COALESCE(elem->>'dataUrl', ''), COALESCE(elem->>'mimeType', '')
		FROM thread_events te,
		     jsonb_array_elements(CASE WHEN jsonb_typeof(te.payload->'attachments') = 'array' THEN te.payload->'attachments' ELSE '[]'::jsonb END) AS elem
		WHERE te.thread_id = $1
		  AND te.event_type = 'turn_steered'
		  AND elem->>'id' = $2
		  AND COALESCE(elem->>'dataUrl', '') <> ''
		LIMIT 1
	`, threadID, attachmentID).Scan(&dataURL, &mediaType)
	if err == nil {
		return dataURL, mediaType, nil
	}
	return "", "", mapNotFound(err)
}

func attachTurnUsageAndSteers(turns []protocol.TurnRecord, usages []protocol.TurnUsage, steerEvents []turnSteerEvent) {
	usageByTurn := make(map[string]*protocol.TurnUsage, len(usages))
	for i := range usages {
		u := usages[i]
		usageByTurn[u.TurnID] = &u
	}
	steersByTurn := make(map[string][]string)
	for _, se := range steerEvents {
		steersByTurn[se.turnID] = append(steersByTurn[se.turnID], se.text)
	}
	for i := range turns {
		if u, ok := usageByTurn[turns[i].ID]; ok {
			turns[i].Usage = u
		}
		if steers, ok := steersByTurn[turns[i].ID]; ok && len(steers) > 0 {
			turns[i].Steers = steers
		}
	}
}

func synthesizeSteerBlocks(threadID string, blocks []protocol.ChatBlock, steerEvents []turnSteerEvent) []protocol.ChatBlock {
	// Synthesize chronological steer blocks for legacy turns where turn_steered
	// was logged in thread_events before normalizer persisted BlockKindSteer rows.
	if len(steerEvents) == 0 {
		return blocks
	}
	existingSteerSeq := make(map[int64]bool)
	existingSteerID := make(map[string]bool)
	for _, b := range blocks {
		if b.Kind == protocol.BlockKindSteer {
			existingSteerSeq[b.Seq] = true
			if b.SteerID != "" {
				existingSteerID[b.SteerID] = true
			}
		}
	}
	added := false
	for _, se := range steerEvents {
		if existingSteerSeq[se.seq] || (se.steerID != "" && existingSteerID[se.steerID]) {
			continue
		}
		id := fmt.Sprintf("steer-%s-%d", se.turnID, se.seq)
		if se.steerID != "" {
			id = "steer-" + se.steerID
		}
		blocks = append(blocks, protocol.ChatBlock{
			ID:       id,
			ThreadID: threadID,
			TurnID:   se.turnID,
			Kind:     protocol.BlockKindSteer,
			Seq:      se.seq,
			SteerID:  se.steerID,
			// Keep a folded steer's ids (TON-332 H3): without them its one surviving source
			// draws the owner's text and images as a one-line crew row.
			MergedSteerIDs: se.mergedIDs,
			Text:           se.text,
			SteerText:      se.text,
			Attachments:    se.attachments,
			Source:         se.source,
			ReplyTo:        se.replyTo,
			FromPerson:     se.fromPerson && se.source == nil,
			CreatedAt:      se.createdAt,
			UpdatedAt:      se.createdAt,
		})
		added = true
	}
	if added {
		sort.SliceStable(blocks, func(i, j int) bool {
			return blocks[i].Seq < blocks[j].Seq
		})
	}
	return blocks
}

func compactAttachmentList(threadID string, atts []protocol.TurnAttachment) {
	escapedThread := url.PathEscape(threadID)
	for i := range atts {
		if atts[i].ID == "" {
			continue
		}
		if atts[i].BlobID != "" {
			if atts[i].Kind == "image" && (atts[i].DataURL == "" || strings.HasPrefix(atts[i].DataURL, "data:")) {
				atts[i].DataURL = fmt.Sprintf("/api/threads/%s/attachments/%s", escapedThread, url.PathEscape(atts[i].ID))
			} else if atts[i].Kind != "image" && strings.HasPrefix(atts[i].DataURL, "data:") {
				atts[i].DataURL = ""
			}
			continue
		}
		if !strings.HasPrefix(atts[i].DataURL, "data:") ||
			len(atts[i].DataURL) <= inlineAttachmentCompactThreshold {
			continue
		}
		if atts[i].Kind == "image" {
			atts[i].DataURL = fmt.Sprintf("/api/threads/%s/attachments/%s", escapedThread, url.PathEscape(atts[i].ID))
		} else {
			// Non-image binary blobs (e.g. QuickTime videos attached as kind="file") are never
			// rendered as <img> thumbnails in the transcript; strip the multi-MB base64 dataUrl.
			atts[i].DataURL = ""
		}
	}
}

func compactInlineAttachments(threadID string, turns []protocol.TurnRecord, blocks []protocol.ChatBlock) {
	for i := range turns {
		if len(turns[i].Attachments) > 0 {
			compactAttachmentList(threadID, turns[i].Attachments)
		}
	}
	for i := range blocks {
		if blocks[i].Kind == protocol.BlockKindSteer && len(blocks[i].Attachments) > 0 {
			compactAttachmentList(threadID, blocks[i].Attachments)
		}
	}
}

type turnSteerEvent struct {
	seq         int64
	turnID      string
	steerID     string
	mergedIDs   []string
	text        string
	attachments []protocol.TurnAttachment
	source      *protocol.MessageSource
	replyTo     *protocol.TurnReplyRef
	fromPerson  bool
	createdAt   string
}

func listTurnSteerEventsForTurns(ctx context.Context, q rowQuerier, threadID string, turnIDs []string) ([]turnSteerEvent, error) {
	if len(turnIDs) == 0 {
		return nil, nil
	}
	rows, err := q.Query(ctx, `
		SELECT seq, turn_id, payload, created_at
		FROM thread_events
		WHERE thread_id = $1 AND event_type = 'turn_steered' AND turn_id = ANY($2)
		ORDER BY seq ASC
	`, threadID, turnIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanTurnSteerEvents(rows)
}

func scanTurnSteerEvents(rows pgx.Rows) ([]turnSteerEvent, error) {
	var out []turnSteerEvent
	for rows.Next() {
		var seq int64
		var turnID string
		var rawPayload []byte
		var createdAt time.Time
		if err := rows.Scan(&seq, &turnID, &rawPayload, &createdAt); err != nil {
			return nil, err
		}
		var ev struct {
			SteerID     string                    `json:"steerId"`
			MergedIDs   []string                  `json:"mergedSteerIds"`
			Text        string                    `json:"text"`
			SteerText   string                    `json:"steerText"`
			Attachments []protocol.TurnAttachment `json:"attachments"`
			Source      *protocol.MessageSource   `json:"source"`
			ReplyTo     *protocol.TurnReplyRef    `json:"replyTo"`
			FromPerson  bool                      `json:"fromPerson"`
		}
		if json.Unmarshal(rawPayload, &ev) == nil {
			txt := strings.TrimSpace(ev.SteerText)
			if txt == "" {
				txt = strings.TrimSpace(ev.Text)
			}
			if txt != "" || len(ev.Attachments) > 0 {
				out = append(out, turnSteerEvent{
					seq:         seq,
					turnID:      turnID,
					steerID:     strings.TrimSpace(ev.SteerID),
					mergedIDs:   ev.MergedIDs,
					text:        txt,
					attachments: ev.Attachments,
					source:      ev.Source,
					replyTo:     ev.ReplyTo,
					fromPerson:  ev.FromPerson,
					createdAt:   createdAt.UTC().Format(time.RFC3339Nano),
				})
			}
		}
	}
	return out, rows.Err()
}
