package turn_test

import (
	"context"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// threadWithAutoTitle returns the thread once its automatic title is set. That happens in the
// background and may be after the turn ended (TON-385).
func threadWithAutoTitle(t *testing.T, store *memStore, id string) protocol.Thread {
	t.Helper()
	var th protocol.Thread
	waitFor(t, func() bool {
		th, _ = store.GetThread(context.Background(), id)
		return th.TitleSource == "auto"
	})
	return th
}
