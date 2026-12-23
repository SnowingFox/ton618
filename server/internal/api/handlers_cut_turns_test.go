package api

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Who may send what waits after a cut run: everybody who may write in the thread, and no agent.
func TestSendAfterCutIsForPeopleWhoMayWrite(t *testing.T) {
	f := newSharingFixture(t)
	th := f.thread("workspace", false)
	if _, err := f.store.StartTurnHold(f.ctx, "test", 5); err != nil { // so that no agent starts here
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = f.store.EndTurnHold(f.ctx, "test") })
	path := "/api/threads/" + th.ID + "/queue/send-after-cut"
	wait := func(cut string) {
		t.Helper()
		if _, err := f.store.EnqueueThreadMessage(f.ctx, protocol.QueuedMessage{ThreadID: th.ID, SenderUserID: f.creator.ID, Message: "next"}, th.WorkspaceID); err != nil {
			t.Fatal(err)
		}
		if _, err := f.store.Pool().Exec(f.ctx, `UPDATE thread_queued_messages SET after_cut = $2 WHERE thread_id = $1`, th.ID, cut); err != nil {
			t.Fatal(err)
		}
	}
	wait("cut-1")

	var detail protocol.ThreadDetail
	if err := json.Unmarshal(f.do(f.viewerTok, "", "GET", "/api/threads/"+th.ID, nil).Body.Bytes(), &detail); err != nil || len(detail.QueuedMessages) != 1 || detail.QueuedMessages[0].AfterCut != "cut-1" {
		t.Fatalf("the thread shows %+v, %v", detail.QueuedMessages, err)
	}
	agent, err := f.authn.IssueTurnTokenForUser(f.ctx, th.WorkspaceID, f.creator.ID, th.ID, "tu-cut-"+randomHex(3), "", "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		who, token, turn string
		want             int
	}{
		{"somebody who may only read", f.viewerTok, "cut-1", http.StatusForbidden},
		{"somebody outside the workspace", f.outsideTok, "cut-1", http.StatusNotFound},
		{"the thread's own agent", agent, "cut-1", http.StatusForbidden},
		{"an editor without a turn", f.editorTok, "", http.StatusBadRequest},
		{"an editor with an old page", f.editorTok, "cut-0", http.StatusConflict},
		{"an editor", f.editorTok, "cut-1", http.StatusNoContent},
		{"the owner afterwards", f.creatorTok, "cut-1", http.StatusConflict},
	} {
		if rec := f.do(tc.token, "", "POST", path, map[string]any{"turnId": tc.turn}); rec.Code != tc.want {
			t.Errorf("%s: %d %s, want %d", tc.who, rec.Code, rec.Body, tc.want)
		}
	}
}
