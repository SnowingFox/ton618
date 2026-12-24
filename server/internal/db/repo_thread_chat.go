package db

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// ChatQuery picks a part of a conversation: one turn, or the last Turns turns (before turn index Before when > 0).
type ChatQuery struct {
	Turns  int
	Before int
	TurnID string
}

// ThreadChat reads the messages of a thread without the work between them (TON-428). It never loads tool calls, so
// a crew can read a long captain chat cheaply. What a turn's answer is says protocol.AnswerOf.
func (d *DB) ThreadChat(ctx context.Context, th protocol.Thread, q ChatQuery) (protocol.ThreadChat, error) {
	out := protocol.ThreadChat{ThreadID: th.ID, ThreadCode: th.Code, Title: th.Title, IsCaptain: th.IsCaptain, Messages: []protocol.ChatMessage{}}
	err := d.readAtOneMoment(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id, turn_index, user_message, attachments, source, started_at FROM turns
			WHERE thread_id = $1 AND ($2 = '' OR id = $2) AND ($3 = 0 OR turn_index < $3)
			ORDER BY turn_index DESC, created_at DESC LIMIT $4`, th.ID, q.TurnID, q.Before, max(q.Turns, 1))
		if err != nil {
			return fmt.Errorf("read chat turns: %w", err)
		}
		index, ids, oldest := map[string]int{}, []string{}, 0
		type placed struct {
			seq int64 // 0 = the message that started the turn
			protocol.ChatMessage
		}
		var all []placed
		var id string
		var n int
		var text string
		var rawAtts, rawSource []byte
		var at *time.Time
		if _, err := pgx.ForEachRow(rows, []any{&id, &n, &text, &rawAtts, &rawSource, &at}, func() error {
			index[id], oldest = n, n
			ids = append(ids, id)
			m := protocol.ChatMessage{Ref: id, TurnID: id, TurnIndex: n, Text: text}
			_ = json.Unmarshal(rawAtts, &m.Attachments)
			if len(rawSource) > 0 {
				_ = json.Unmarshal(rawSource, &m.Source)
			}
			if at != nil {
				m.At = at.UTC().Format(time.RFC3339Nano)
			}
			all = append(all, placed{0, m})
			return nil
		}); err != nil {
			return fmt.Errorf("read chat turns: %w", err)
		}
		if len(ids) == 0 {
			if q.TurnID != "" {
				return ErrNotFound
			}
			return nil
		}
		steers, err := listTurnSteerEventsForTurns(ctx, tx, th.ID, ids)
		if err != nil {
			return err
		}
		for _, s := range steers {
			all = append(all, placed{s.seq, protocol.ChatMessage{Ref: s.turnID + "/" + s.steerID, TurnID: s.turnID, TurnIndex: index[s.turnID],
				Source: s.source, Text: s.text, Attachments: s.attachments, At: s.createdAt}})
		}
		for i := range all {
			all[i].From = chatFrom(all[i].Source)
		}
		rows, err = tx.Query(ctx, `SELECT turn_id, seq, payload->>'content', created_at, COALESCE(`+askedAt("e.turn_id")+`, $3)
			FROM `+partEnds("thread_id = $1 AND turn_id = ANY($2)")+` e ORDER BY turn_id, seq`, th.ID, ids, protocol.NobodyAsked)
		if err != nil {
			return fmt.Errorf("read chat answers: %w", err)
		}
		type texts struct {
			ends  []protocol.TurnText
			at    map[int64]time.Time
			asked int64
		}
		said := map[string]*texts{}
		var seq, asked int64
		if _, err := pgx.ForEachRow(rows, []any{&id, &seq, &text, &at, &asked}, func() error {
			if !th.IsCaptain {
				asked = 0 // only a captain keeps notes from its reader
			}
			if said[id] == nil {
				said[id] = &texts{at: map[int64]time.Time{}, asked: asked}
			}
			said[id].ends = append(said[id].ends, protocol.TurnText{Seq: seq, Text: text})
			said[id].at[seq] = at.UTC()
			return nil
		}); err != nil {
			return fmt.Errorf("read chat answers: %w", err)
		}
		for id, t := range said {
			if a, ok := protocol.AnswerOf(t.ends, t.asked); ok {
				all = append(all, placed{a.Seq, protocol.ChatMessage{Ref: id + "/answer", TurnID: id, TurnIndex: index[id], From: "self", Text: a.Text, At: t.at[a.Seq].Format(time.RFC3339Nano)}})
			}
		}
		slices.SortStableFunc(all, func(a, b placed) int {
			return cmp.Or(cmp.Compare(a.TurnIndex, b.TurnIndex), cmp.Compare(a.seq, b.seq))
		})
		for _, m := range all {
			CompactAttachmentRefs(th.ID, m.Attachments)
			out.Messages = append(out.Messages, m.ChatMessage)
		}
		if q.TurnID == "" {
			return tx.QueryRow(ctx, `SELECT COALESCE((SELECT $2::int WHERE EXISTS (SELECT 1 FROM turns WHERE thread_id = $1 AND turn_index < $2)), 0)`, th.ID, oldest).Scan(&out.Before)
		}
		return nil
	})
	return out, err
}

func chatFrom(source *protocol.MessageSource) string {
	switch {
	case source.FromPerson():
		return "person"
	case source.Kind == protocol.MessageSourceThread:
		return "thread"
	}
	return "system"
}

// CaptainTurnBehindCrew is the captain's turn that last sent this crew a message starting a turn ("" = not recorded).
func (d *DB) CaptainTurnBehindCrew(ctx context.Context, crewID, captainID string) (string, error) {
	var id string
	err := d.pool.QueryRow(ctx, `SELECT COALESCE((SELECT source->>'turnId' FROM turns
		WHERE thread_id = $1 AND source->>'kind' = 'thread' AND source->>'threadId' = $2 AND COALESCE(source->>'turnId', '') <> ''
		ORDER BY turn_index DESC LIMIT 1), '')`, crewID, captainID).Scan(&id)
	return id, err
}

// peopleLookBack is how many turns PeopleWrote goes back for a turn in which a person wrote.
const peopleLookBack = 10

// PeopleWrote returns what people wrote in a turn of th, or in the last turn before it in which one did.
func (d *DB) PeopleWrote(ctx context.Context, th protocol.Thread, turnID string) ([]protocol.ChatMessage, error) {
	var index int
	if err := d.pool.QueryRow(ctx, `SELECT turn_index FROM turns WHERE id = $1 AND thread_id = $2`, turnID, th.ID).Scan(&index); err != nil {
		return nil, mapNotFound(err)
	}
	chat, err := d.ThreadChat(ctx, th, ChatQuery{Turns: peopleLookBack, Before: index + 1})
	if err != nil {
		return nil, err
	}
	var out []protocol.ChatMessage
	for i := len(chat.Messages) - 1; i >= 0; i-- {
		m := chat.Messages[i]
		if len(out) > 0 && m.TurnID != out[0].TurnID {
			break
		}
		if m.From == "person" {
			out = slices.Insert(out, 0, m)
		}
	}
	return out, nil
}
