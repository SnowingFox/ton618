package turn

import (
	"context"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// parentCarryoverPrefix is the opening context of a side thread's first turn (TON-163): its
// parent's conversation, carried over like a TON-141 hand-off (full transcript within budget,
// the parent's stored summary for older turns), followed by a blank line. "" when the parent
// has no turns yet or can't be read. No summary is written here: a side thread must start
// quickly; the parent's stored summary is reused when there is one.
func (c *Coordinator) parentCarryoverPrefix(ctx context.Context, side protocol.Thread, turnID string, window int, norm *Normalizer) string {
	pid := strings.TrimSpace(side.ParentThreadID)
	if pid == "" {
		return ""
	}
	parent, err := c.store.GetThread(ctx, pid)
	if err != nil || parent.WorkspaceID != side.WorkspaceID {
		return ""
	}
	res := c.buildCarryover(ctx, parent, "", window, carryoverReasonSideThread, nil)
	if strings.TrimSpace(res.Section) == "" {
		return ""
	}
	if norm != nil {
		emitCarryoverStatus(ctx, norm, turnID, carryoverStatusInput(res, side.ModelKey))
	}
	return res.Section + "\n\n"
}
