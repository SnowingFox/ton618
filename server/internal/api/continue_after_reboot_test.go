package api

import (
	"testing"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// The server's own computer was restarted while seven threads worked there. All of them go on, two in each round, in their
// old sessions and with the message that tells them so (TON-514).
func TestAllThreadsGoOnAfterARebootAFewAtATime(t *testing.T) {
	f := newRestartFixture(t)
	f.online()
	f.exec(`UPDATE turns SET status = 'cancelled' WHERE status IN ('queued', 'running')`)
	f.exec(`UPDATE nodes SET boot_id = 'before' WHERE id = $1`, db.DefaultLocalNodeID)
	// This team's computer stands for the server's own one.
	f.exec(`INSERT INTO execution_targets (id, workspace_id, node_id, kind, name) VALUES ($1, $2, $3, 'local', 'own')`, "own-"+f.teamWS.ID, f.teamWS.ID, db.DefaultLocalNodeID)
	var cut []protocol.TurnRecord
	for range 7 {
		th := f.thread("workspace", false)
		f.exec(`UPDATE threads SET harness_session_id = 'session', target_id = $2 WHERE id = $1`, th.ID, "own-"+f.teamWS.ID)
		tr, err := f.store.StartThreadTurn(f.ctx, protocol.TurnRecord{ThreadID: th.ID, UserID: f.creator.ID, CausedBy: f.creator.ID, CausedVia: protocol.SignInWeb, CausedDirectly: true, UserMessage: "work", Harness: protocol.HarnessClaudeCode, Status: protocol.TurnStatusRunning}, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.store.UpsertBlock(f.ctx, protocol.ChatBlock{ID: "text-" + tr.ID, ThreadID: th.ID, TurnID: tr.ID, Kind: protocol.BlockKindText, Text: "I'm at it"}); err != nil {
			t.Fatal(err)
		}
		cut = append(cut, tr)
	}
	if _, err := f.store.ReconcileAtStart(f.ctx, nil, db.ServerStart{BootID: uuid.NewString(), GoOn: true}); err != nil {
		t.Fatal(err)
	}
	// It runs on the team's node here, which is online.
	f.exec(`UPDATE execution_targets SET node_id = $2 WHERE id = $1`, "own-"+f.teamWS.ID, "node-"+f.teamWS.ID)
	went := func() (n int) {
		for _, tr := range cut {
			if next := f.next(tr); next != nil {
				if next.UserID != f.creator.ID || next.Cause() != tr.Cause().Follows() || next.CausedVia != protocol.SignInWeb || next.UserMessage != continueMessage || next.Source.CutTurnID != tr.ID {
					t.Fatalf("it goes on as %+v", next)
				}
				n++
			}
		}
		return n
	}
	for _, want := range []int{2, 4, 6, 7, 7} {
		if f.round(); went() != want {
			t.Fatalf("%d went on, want %d", went(), want)
		}
	}
	for _, tr := range cut {
		if warn, err := f.store.WarnAfterCut(f.ctx, tr.ThreadID); err != nil || warn {
			t.Errorf("it is told about the cut twice: %v, %v", warn, err)
		}
	}
}
