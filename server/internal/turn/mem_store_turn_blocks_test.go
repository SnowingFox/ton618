package turn_test

import (
	"context"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func (s *memStore) StoreTurnBlocks(ctx context.Context, _ string, blocks []protocol.ChatBlock, _ int64, _ bool) error {
	for _, b := range blocks {
		_, _ = s.UpsertBlock(ctx, b)
	}
	return nil
}

func (s *memStore) StoreUnstoredEvents(context.Context, string) error { return nil }
