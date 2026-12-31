package turn

import (
	"context"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// longThreadStore is the optional Store extension (satisfied by *db.DB) for questions about a thread that don't need all of it.
// A captain's thread of 2,000 turns has 16 MB of turns and 57 MB of blocks (TON-635).
type longThreadStore interface {
	LastTurnBefore(ctx context.Context, threadID, turnID string) (*protocol.TurnRecord, error)
	ListBlocksOfKind(ctx context.Context, threadID string, kind protocol.BlockKind) ([]protocol.ChatBlock, error)
	NameSession(ctx context.Context, threadID string, harness protocol.HarnessID, sessionID string) error
}

func (c *Coordinator) blocksOfKind(ctx context.Context, threadID string, kind protocol.BlockKind) ([]protocol.ChatBlock, error) {
	if s, ok := c.store.(longThreadStore); ok {
		return s.ListBlocksOfKind(ctx, threadID, kind)
	}
	return c.store.ListBlocks(ctx, threadID)
}
