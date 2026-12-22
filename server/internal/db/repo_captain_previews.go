package db

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// captainPreviewTurns is how far back the preview of a captain looks, turns that surely show nothing aside.
const captainPreviewTurns = 20

// captainPreviews is the newest message that the chat of each captain shows (TON-357), so the captain list never
// previews one that the chat hides.
func (d *DB) captainPreviews(ctx context.Context, workspaceID string) (map[string]string, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT c.id, t.id, t.status, t.source, b.block
		FROM threads c
		CROSS JOIN LATERAL (
			SELECT id, turn_index, status, source FROM turns t
			WHERE thread_id = c.id AND (source->>'report' IS DISTINCT FROM 'routine' OR status IN ('failed', 'cancelled') OR EXISTS (
				SELECT 1 FROM thread_blocks b WHERE b.turn_id = t.id AND (kind IN ('error', 'plan', 'question', 'approval')
					OR (kind = 'steer' AND payload->'source'->>'report' IS DISTINCT FROM 'routine')
					OR (kind = 'tool_call' AND payload->>'toolName' = $2)
					OR (kind = 'text' AND payload->>'content' ~ '!\[|~~~|`+"```"+`'))))
			ORDER BY turn_index DESC LIMIT $3) t
		CROSS JOIN LATERAL (
			SELECT seq, CASE WHEN kind = 'tool_call'
				THEN jsonb_build_object('kind', kind, 'toolName', payload->'toolName', 'input', jsonb_build_object('via', payload->'input'->'via'))
				ELSE payload - 'task' - 'files' || jsonb_build_object('kind', kind) END AS block
			FROM thread_blocks WHERE turn_id = t.id) b
		WHERE c.workspace_id = $1 AND c.is_captain AND NOT c.archived
		ORDER BY c.id, t.turn_index DESC, b.seq`, workspaceID, protocol.ForOwnerToolName, captainPreviewTurns)
	if err != nil {
		return nil, fmt.Errorf("list captain previews: %w", err)
	}
	defer rows.Close()

	out := map[string]string{}
	var captain, turn, status string
	var source *protocol.MessageSource
	var blocks []protocol.ChatBlock
	add := func() {
		if turn != "" && out[captain] == "" {
			out[captain] = lastChatMessage(status, source, blocks)
		}
	}
	for rows.Next() {
		var c, t, s string
		var src *protocol.MessageSource
		var raw []byte
		if err := rows.Scan(&c, &t, &s, &src, &raw); err != nil {
			return nil, fmt.Errorf("scan captain preview: %w", err)
		}
		if t != turn {
			add()
			captain, turn, status, source, blocks = c, t, s, src, nil
		}
		var b protocol.ChatBlock
		if json.Unmarshal(raw, &b) == nil { // one odd block must not cost every captain its preview
			blocks = append(blocks, b)
		}
	}
	add()
	return out, rows.Err()
}

var (
	silentReplyRE = regexp.MustCompile("(?i)^`?\\[\\s*no[-_\\s]?reply\\s*\\]`?$")
	chatMediaRE   = regexp.MustCompile("(?im)!\\[|^ {0,3}(?:`{3,}|~{3,})[ \\t]*(?:files|tree|svg|chart|viz|mermaid)\\b")
)

// reportMinChars: a text this long is a report, and a person's turn shows it also when work follows
// (REPORT_TEXT_MIN_CHARS in transcript-segments.ts).
const reportMinChars = 280

// lastChatMessage is the last message of the captain that its chat shows of a turn, "" when it shows none. It
// follows captainTexts in packages/views/thread/crew-update-visibility.ts. Both run on
// testdata/captain_chat_cases.json: a new rule there needs a case, and then a line here.
func lastChatMessage(status string, source *protocol.MessageSource, blocks []protocol.ChatBlock) (shown string) {
	report := func(src *protocol.MessageSource, files int) string {
		if src == nil || files > 0 {
			return ""
		}
		if src.Kind == protocol.MessageSourceFlow {
			return string(protocol.CrewReportDone)
		}
		return string(src.Report)
	}
	from := report(source, 0)
	// A person wrote, or anyone else who is no crew.
	person := func(src *protocol.MessageSource) bool {
		return src == nil || src.Report == "" && (src.IsBot || src.Kind != protocol.MessageSourceThread && src.Kind != protocol.MessageSourceCrewUpdate)
	}
	marked, last := from != "", 0 // every message has a mark; where the last one came in
	whole := status == "failed" || status == "cancelled"
	for i, b := range blocks {
		switch b.Kind {
		case protocol.BlockKindSteer:
			marked, last = marked && report(b.Source, len(b.Attachments)) != "", i
		case protocol.BlockKindPlan, protocol.BlockKindQuestion, protocol.BlockKindApproval:
			whole = true
		}
	}
	if marked && !whole && (status == "running" || status == "queued") {
		blocks = blocks[:last] // while such a turn runs, the chat shows only its finished part
	}

	// open: the owner hears about what comes next. Since the last message that came in: closing is the last
	// word, said the last thing said, drawn what a person's turn shows without a last word, noted whether the
	// captain marked the turn itself.
	asked := whole || person(source)
	open := asked || from != string(protocol.CrewReportRoutine) || slices.ContainsFunc(blocks, func(b protocol.ChatBlock) bool {
		return b.Kind == protocol.BlockKindSteer && (len(b.Attachments) > 0 || person(b.Source)) // somebody wrote: nothing is hidden
	})
	closing, said, drawn, noted, silent, worked := "", "", "", false, false, false
	end := func() {
		switch {
		case closing != "" && open:
			shown = closing
		case noted && said != "":
			shown = said
		case asked && drawn != "" && !(worked && silent):
			shown = drawn
		}
		if silent && marked {
			open = whole
		}
		closing, said, drawn, noted, silent, worked = "", "", "", false, false, false
	}
	for _, b := range blocks {
		switch b.Kind {
		case protocol.BlockKindSteer:
			end()
			open = open || report(b.Source, len(b.Attachments)) != string(protocol.CrewReportRoutine)
			asked = whole || person(b.Source)
		case protocol.BlockKindText:
			text := strings.TrimSpace(b.Content)
			if text == "" {
				continue
			}
			if silent = silentReplyRE.MatchString(text); silent {
				closing = ""
				continue
			}
			closing, said = text, text
			if !worked || utf8.RuneCountInString(text) >= reportMinChars {
				drawn = text
			}
			if chatMediaRE.MatchString(text) {
				shown = text
			}
		case protocol.BlockKindToolCall:
			tool := protocol.DescribeTool(b.ToolName)
			switch {
			case tool.Kind == protocol.ToolKindForOwner:
				open, noted = true, noted || b.Input["via"] != "ask"
			case tool.Display != protocol.ToolDisplayHidden && tool.Kind != protocol.ToolKindActionCard:
				closing, worked = "", true
				if utf8.RuneCountInString(drawn) < reportMinChars {
					drawn = ""
				}
			}
		case protocol.BlockKindError:
			shown = b.Message
		case protocol.BlockKindPlan:
			shown = b.Overview
		case protocol.BlockKindTask:
			closing, drawn, worked = "", "", true
		}
	}
	end()
	return shown
}
