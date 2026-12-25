package db

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// ThreadNames reports whether one of texts stands in a message of the thread: what the agent wrote, a plan, or what was sent
// to it. What its tools printed doesn't count.
func (d *DB) ThreadNames(ctx context.Context, threadID string, texts []string) (bool, error) {
	var found bool
	err := d.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM thread_blocks b, unnest($2::text[]) AS t(name)
			WHERE b.thread_id = $1 AND b.kind IN ('text', 'plan')
			  AND (strpos(b.payload->>'content', t.name) > 0 OR strpos(b.payload->>'markdown', t.name) > 0)
		) OR EXISTS (
			SELECT 1 FROM turns u, unnest($2::text[]) AS t(name)
			WHERE u.thread_id = $1 AND strpos(u.user_message, t.name) > 0
		) OR EXISTS (
			SELECT 1 FROM thread_events e, unnest($2::text[]) AS t(name)
			WHERE e.thread_id = $1 AND e.event_type = 'turn_steered'
			  AND (strpos(e.payload->>'steerText', t.name) > 0 OR strpos(e.payload->>'text', t.name) > 0)
		)`, threadID, texts).Scan(&found)
	if err != nil {
		return false, fmt.Errorf("look for a name in a thread: %w", err)
	}
	if found {
		return true, nil
	}
	// The blocks of a running answer are stored only now and then.
	last, err := d.GetThreadDetailWindow(ctx, threadID, ThreadDetailOptions{LimitTurns: 1})
	if err != nil {
		return false, err
	}
	names := func(s string) bool {
		return slices.ContainsFunc(texts, func(t string) bool { return strings.Contains(s, t) })
	}
	for _, b := range last.Blocks {
		switch b.Kind {
		case protocol.BlockKindText, protocol.BlockKindPlan:
			if names(b.Content) || names(b.Markdown) {
				return true, nil
			}
		}
	}
	return slices.ContainsFunc(last.BtwEntries, func(e protocol.BtwAnswer) bool { return names(e.Answer) }), nil
}
