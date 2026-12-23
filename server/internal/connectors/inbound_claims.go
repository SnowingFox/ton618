package connectors

import (
	"context"
	"time"

	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// claim marks an external message as handled; false means it was already delivered.
func (m *Manager) claim(ctx context.Context, connectorID, externalID string) bool {
	fresh, err := m.deps.Store.MarkConnectorMessage(ctx, connectorID, externalID)
	if err != nil {
		m.log.Printf("connector %s: dedupe %s: %s", connectorID, externalID, errkind.Of(err))
		return false
	}
	return fresh
}

func (m *Manager) unclaim(connectorID, externalID string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = m.deps.Store.UnmarkConnectorMessage(ctx, connectorID, externalID)
}

// noteHeld tells the chat that its message waits for an update.
func (in inbound) noteHeld(q *protocol.QueuedMessage) {
	if q != nil && q.Held && in.onHeld != nil {
		in.onHeld()
	}
}
