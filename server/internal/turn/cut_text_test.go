package turn_test

import (
	"context"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// Editing the first message makes a new title from it. The database refused one that ended in half a character, when the old
// message was gone already (TON-566).
func TestEditedFirstMessageWithALongLine(t *testing.T) {
	e := newHoldEnv(t)
	ctx := context.Background()
	c := e.server()
	for shift := range 3 {
		th, err := e.store.CreateThread(ctx, protocol.Thread{WorkspaceID: e.ws, TargetID: db.DefaultLocalTargetID, Title: "New Thread", Harness: protocol.HarnessClaudeCode, PermissionMode: "default", Status: protocol.ThreadStatusIdle, Cwd: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		first, err := c.StartTurn(ctx, th.ID, turn.StartTurnInput{Message: "First question"})
		if err != nil {
			t.Fatal(err)
		}
		e.finish <- struct{}{}
		_ = c.WaitThreadIdle(ctx, th.ID)
		text := strings.Repeat("a", shift) + strings.Repeat("请检查这个文件", 10)
		if _, err = c.EditTurn(ctx, th.ID, first.ID, text, turn.StartTurnInput{}); err != nil {
			t.Errorf("shifted by %d: %v", shift, err)
			continue
		}
		e.finish <- struct{}{}
		_ = c.WaitThreadIdle(ctx, th.ID)
		turns, err := e.store.ListTurns(ctx, th.ID)
		got, _ := e.store.GetThread(ctx, th.ID)
		if err != nil || len(turns) != 1 || turns[0].UserMessage != text || !strings.HasPrefix(text, strings.TrimSuffix(got.Title, "...")) || len(got.Title) < 73 {
			t.Errorf("shifted by %d: %d turns, title %q, %v", shift, len(turns), got.Title, err)
		}
	}
}
