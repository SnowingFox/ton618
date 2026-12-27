package turn

import (
	"context"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A project that can't run where its thread is ends the turn with one code and the reason, whoever asks (TON-576): the page
// offers the project then and no Retry, which gives the same answer again.
func TestAPlaceTheProjectCantRunInIsRefusedTheSameWay(t *testing.T) {
	ctx := context.Background()
	folder := func(store *checkoutTestStore, removed bool) {
		store.targets["studio"] = protocol.ExecutionTarget{ID: "studio", NodeID: "studio-node", Name: "Studio Mac", Kind: protocol.TargetKindLocal}
		store.projects["p1"] = protocol.Project{ID: "p1", WorkspaceID: "ws", Name: "web", TargetID: "studio", Cwd: "/Users/someone/dev/web", LocalFolder: true, ComputerRemoved: removed}
	}
	want := func(store *checkoutTestStore, id, why string, started int) {
		t.Helper()
		turns, _ := store.ListTurns(ctx, id)
		if len(turns) != 1 || turns[0].Status != protocol.TurnStatusFailed || turns[0].ErrorCode != protocol.ErrCodeProjectPlace || !strings.Contains(turns[0].ErrorMessage, why) || started != 0 {
			t.Errorf("%s: %+v, the agent started %d times", id, turns, started)
		}
		if thr, _ := store.GetThread(ctx, id); thr.CheckoutStatus != nil {
			t.Errorf("%s still offers %q for %q", id, thr.CheckoutStatus.Fix, thr.CheckoutStatus.Error)
		}
	}
	for removed, why := range map[bool]string{false: "web is a folder on one computer and runs only there", true: "web has no folder on a computer any more, so nothing can run in it"} {
		store, _, run, c := setupFolderProject(t)
		folder(store, removed)
		runTurnAndWait(t, c, "hi")
		want(store, "thr", why, promptCount(run))

		store, gt, req, c, home := setupDeviceCaptain(t, "")
		close(gt.gate)
		folder(store, removed)
		store.threads["side"] = protocol.Thread{ID: "side", WorkspaceID: "ws", ProjectID: "p1", TargetID: "laptop", ParentThreadID: "cap", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle, Cwd: home}
		for _, id := range []string{"cap", "side"} {
			if _, err := c.StartTurn(ctx, id, StartTurnInput{Message: "hi"}); err != nil {
				t.Fatal(err)
			}
			if err := c.WaitThreadIdle(ctx, id); err != nil {
				t.Fatal(err)
			}
			req.mu.Lock()
			started := len(req.reqs)
			req.mu.Unlock()
			want(store, id, why, started)
		}
	}
}
