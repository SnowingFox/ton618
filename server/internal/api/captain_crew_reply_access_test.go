package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TestCrewReplyReadFollowsCrewAccess (TON-349 H1): a captain's reply to a PRIVATE crew is read
// through the crew's own access. A workspace member who can see the (workspace-visible) captain
// but not the crew gets `private: true` and none of the text; the crew's creator gets the text.
// Nothing about the reply sits in the captain's stored record.
func TestCrewReplyReadFollowsCrewAccess(t *testing.T) {
	f := newSharingFixture(t)
	captain := f.thread("workspace", true)
	crew, err := f.store.CreateThread(f.ctx, protocol.Thread{
		WorkspaceID: f.teamWS.ID, TargetID: "tgt-" + f.teamWS.ID, CreatedByUserID: f.creator.ID,
		Visibility: "private", Title: "Private crew", Harness: protocol.HarnessClaudeCode,
		Status: protocol.ThreadStatusIdle, CaptainID: captain.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	capTurn, err := f.store.CreateTurn(f.ctx, protocol.TurnRecord{ID: "tu-cap-h1-" + crew.ID[:6], ThreadID: captain.ID, UserMessage: "[crew update]", Harness: protocol.HarnessClaudeCode, Status: protocol.TurnStatusCompleted})
	if err != nil {
		t.Fatal(err)
	}
	crewTurn, err := f.store.CreateTurn(f.ctx, protocol.TurnRecord{
		ID: "tu-crew-h1-" + crew.ID[:6], ThreadID: crew.ID, Harness: protocol.HarnessClaudeCode, Status: protocol.TurnStatusCompleted,
		UserMessage: threadMessageHeader(captain) + "\nSECRET-PLAN: rotate the prod keys tonight.",
		Source:      threadMessageSource(captain, crew, false),
	})
	if err != nil {
		t.Fatal(err)
	}
	// What RecordCrewReply writes: ids only.
	if _, err := f.store.UpsertBlock(f.ctx, protocol.ChatBlock{
		ID: "b-h1-" + crew.ID[:6], ThreadID: captain.ID, TurnID: capTurn.ID, Seq: 1, Kind: protocol.BlockKindToolCall,
		CallID: "crew-reply-h1", ToolName: protocol.CrewReplyToolName, Status: string(protocol.ToolCallCompleted),
		Input: map[string]any{"threadId": crew.ID, "via": "tell", "turnId": crewTurn.ID, "at": "2026-12-22T01:00:00Z"},
	}); err != nil {
		t.Fatal(err)
	}
	path := "/api/threads/" + captain.ID + "/crew-replies/crew-reply-h1"

	// The viewer sees the captain (workspace) but not the private crew.
	if rec := f.do(f.viewerTok, f.teamWS.ID, http.MethodGet, "/api/threads/"+captain.ID, nil); rec.Code != http.StatusOK {
		t.Fatalf("viewer can't read the workspace captain: %d", rec.Code)
	}
	rec := f.do(f.viewerTok, f.teamWS.ID, http.MethodGet, path, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"private":true`) || strings.Contains(rec.Body.String(), "SECRET-PLAN") {
		t.Fatalf("viewer read of a private crew's reply: %d %s", rec.Code, rec.Body)
	}
	// The captain's own detail (what the viewer's chat loads) carries no reply text either.
	detail := f.do(f.viewerTok, f.teamWS.ID, http.MethodGet, "/api/threads/"+captain.ID, nil)
	if strings.Contains(detail.Body.String(), "SECRET-PLAN") || strings.Contains(detail.Body.String(), "Private crew") {
		t.Fatalf("captain detail leaks the private crew's reply: %s", detail.Body)
	}
	// The crew's creator reads the reply text.
	rec = f.do(f.creatorTok, f.teamWS.ID, http.MethodGet, path, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "SECRET-PLAN") {
		t.Fatalf("creator read of the reply: %d %s", rec.Code, rec.Body)
	}
	// Another workspace can't even find the captain.
	if rec := f.do(f.outsideTok, f.otherWS.ID, http.MethodGet, path, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("outsider read: %d", rec.Code)
	}
	// An unknown call id is 404, not someone else's record.
	if rec := f.do(f.creatorTok, f.teamWS.ID, http.MethodGet, "/api/threads/"+captain.ID+"/crew-replies/nope", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown call id: %d", rec.Code)
	}
}

// TestThreadMessageSourceRelation (TON-349 M4): only the receiving crew's own captain is marked.
func TestThreadMessageSourceRelation(t *testing.T) {
	capA := protocol.Thread{ID: "cap-a", Code: "TH-1", Title: "A", IsCaptain: true}
	capB := protocol.Thread{ID: "cap-b", Code: "TH-2", Title: "B", IsCaptain: true}
	crewOfA := protocol.Thread{ID: "crew-1", CaptainID: "cap-a"}
	peer := protocol.Thread{ID: "crew-2", CaptainID: "cap-a"}
	if got := threadMessageSource(capA, crewOfA, false).Relation; got != "captain" {
		t.Fatalf("own captain -> crew relation = %q", got)
	}
	if got := threadMessageSource(capB, crewOfA, false).Relation; got != "" {
		t.Fatalf("another captain -> crew relation = %q, want none", got)
	}
	if got := threadMessageSource(peer, crewOfA, false).Relation; got != "" {
		t.Fatalf("crew peer relation = %q, want none", got)
	}
	if got := threadMessageSource(capA, capB, false).Relation; got != "" {
		t.Fatalf("captain -> captain relation = %q, want none", got)
	}
}

// TestCrewMessageReport: only a captain's own crew has a report mark, and only `--done` makes it done (TON-357).
func TestCrewMessageReport(t *testing.T) {
	captain := protocol.Thread{ID: "cap", IsCaptain: true}
	crew := protocol.Thread{ID: "crew", CaptainID: "cap"}
	for _, tc := range []struct {
		name           string
		sender, target protocol.Thread
		done           bool
		want           protocol.CrewReport
	}{
		{"own crew, done", crew, captain, true, protocol.CrewReportDone},
		{"own crew", crew, captain, false, protocol.CrewReportRoutine},
		{"another captain's crew", protocol.Thread{ID: "x", CaptainID: "other"}, captain, true, ""},
		{"a thread without a captain", protocol.Thread{ID: "x"}, captain, true, ""},
		{"another captain", protocol.Thread{ID: "cap2", IsCaptain: true, CaptainID: "cap"}, captain, true, ""},
		{"the captain to its crew", captain, crew, true, ""},
		{"crew to fellow crew", crew, protocol.Thread{ID: "crew2", CaptainID: "cap"}, true, ""},
	} {
		if got := threadMessageSource(tc.sender, tc.target, tc.done).Report; got != tc.want {
			t.Errorf("%s: report = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestCrewReplyStatusFollowsDelivery (TON-349 review v3 M8/M10): a queued steer reads "pending"
// until delivered; once its turn_steered event lands it is "delivered" with the text; a steer
// withdrawn before delivery (steer_cancelled), or whose crew turn ended without taking it, is a
// final "cancelled" with no text (the client stops polling).
func TestCrewReplyStatusFollowsDelivery(t *testing.T) {
	f := newSharingFixture(t)
	captain := f.thread("workspace", true)
	crew, err := f.store.CreateThread(f.ctx, protocol.Thread{
		WorkspaceID: f.teamWS.ID, TargetID: "tgt-" + f.teamWS.ID, CreatedByUserID: f.creator.ID,
		Visibility: "workspace", Title: "Crew", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle, CaptainID: captain.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	capTurn, _ := f.store.CreateTurn(f.ctx, protocol.TurnRecord{ID: "tu-cap-m8-" + crew.ID[:6], ThreadID: captain.ID, UserMessage: "[crew update]", Harness: protocol.HarnessClaudeCode, Status: protocol.TurnStatusCompleted})
	crewTurn, _ := f.store.CreateTurn(f.ctx, protocol.TurnRecord{ID: "tu-crew-m8-" + crew.ID[:6], ThreadID: crew.ID, UserMessage: "work", Harness: protocol.HarnessClaudeCode, Status: protocol.TurnStatusRunning})
	record := func(callID, steerID string, seq int64) string {
		if _, err := f.store.UpsertBlock(f.ctx, protocol.ChatBlock{
			ID: "b-" + callID + crew.ID[:6], ThreadID: captain.ID, TurnID: capTurn.ID, Seq: seq, Kind: protocol.BlockKindToolCall,
			CallID: callID, ToolName: protocol.CrewReplyToolName, Status: string(protocol.ToolCallCompleted),
			Input: map[string]any{"threadId": crew.ID, "via": "tell", "turnId": crewTurn.ID, "steerId": steerID},
		}); err != nil {
			t.Fatal(err)
		}
		return "/api/threads/" + captain.ID + "/crew-replies/" + callID
	}
	status := func(path string) (string, string) {
		rec := f.do(f.creatorTok, f.teamWS.ID, http.MethodGet, path, nil)
		var v struct{ Status, Text string }
		_ = json.Unmarshal(rec.Body.Bytes(), &v)
		return v.Status, v.Text
	}

	delivered := record("cr-deliv", "st-deliv", 1)
	if st, _ := status(delivered); st != "pending" {
		t.Fatalf("queued steer status = %q, want pending", st)
	}
	_, _ = f.store.AppendEvent(f.ctx, crew.ID, crewTurn.ID, "turn_steered", map[string]any{"steerId": "st-deliv", "text": "Use 087."})
	if st, text := status(delivered); st != "delivered" || text != "Use 087." {
		t.Fatalf("after delivery: status=%q text=%q", st, text)
	}

	cancelled := record("cr-cancel", "st-cancel", 2)
	_, _ = f.store.AppendEvent(f.ctx, crew.ID, crewTurn.ID, "steer_cancelled", map[string]any{"steerId": "st-cancel"})
	if st, text := status(cancelled); st != "cancelled" || text != "" {
		t.Fatalf("withdrawn steer: status=%q text=%q, want cancelled", st, text)
	}

	orphan := record("cr-orphan", "st-orphan", 3)
	if _, err := f.store.UpdateTurnStatus(f.ctx, crewTurn.ID, protocol.TurnStatusCompleted, "", "", nil); err != nil {
		t.Fatal(err)
	}
	if st, _ := status(orphan); st != "cancelled" {
		t.Fatalf("steer whose turn ended without taking it: status=%q, want cancelled", st)
	}
}

// A captain's message that waits in the crew thread's queue (TON-386) reads "pending" until its turn has
// started, and "cancelled" when it was taken back.
func TestCrewReplyThatWaitsInTheQueue(t *testing.T) {
	f := newSharingFixture(t)
	captain := f.thread("workspace", true)
	crew, err := f.store.CreateThread(f.ctx, protocol.Thread{
		WorkspaceID: f.teamWS.ID, TargetID: "tgt-" + f.teamWS.ID, CreatedByUserID: f.creator.ID,
		Visibility: "workspace", Title: "Crew", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle, CaptainID: captain.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	capTurn, err := f.store.CreateTurn(f.ctx, protocol.TurnRecord{ThreadID: captain.ID, UserMessage: "[crew update]", Harness: protocol.HarnessClaudeCode, Status: protocol.TurnStatusCompleted})
	if err != nil {
		t.Fatal(err)
	}
	tell := func(text string, seq int64) (queuedID, path string) {
		t.Helper()
		q, err := f.store.EnqueueThreadMessage(f.ctx, protocol.QueuedMessage{ThreadID: crew.ID, SenderUserID: f.creator.ID, Message: text, Held: true}, crew.WorkspaceID)
		if err != nil {
			t.Fatal(err)
		}
		callID := "cr-" + q.ID
		if _, err := f.store.UpsertBlock(f.ctx, protocol.ChatBlock{ID: "b-" + q.ID, ThreadID: captain.ID, TurnID: capTurn.ID, Seq: seq, Kind: protocol.BlockKindToolCall,
			CallID: callID, ToolName: protocol.CrewReplyToolName, Status: string(protocol.ToolCallCompleted),
			Input: map[string]any{"threadId": crew.ID, "via": "tell", "queuedId": q.ID}}); err != nil {
			t.Fatal(err)
		}
		return q.ID, "/api/threads/" + captain.ID + "/crew-replies/" + callID
	}
	want := func(path, status, text string) {
		t.Helper()
		var v crewReplyView
		rec := f.do(f.creatorTok, f.teamWS.ID, http.MethodGet, path, nil)
		if json.Unmarshal(rec.Body.Bytes(), &v) != nil || v.Status != status || v.Text != text || v.Pending != (status == crewReplyPending) {
			t.Fatalf("reply = %+v, want %s %q", v, status, text)
		}
	}
	first, firstPath := tell("Review the queue.", 1)
	second, secondPath := tell("And the docs.", 2)
	want(firstPath, crewReplyPending, "")
	if _, err := f.store.StartThreadTurn(f.ctx, protocol.TurnRecord{ThreadID: crew.ID, UserMessage: "Review the queue.", Status: protocol.TurnStatusRunning}, []string{first}, nil); err != nil {
		t.Fatal(err)
	}
	want(firstPath, crewReplyDelivered, "Review the queue.")
	want(secondPath, crewReplyPending, "")
	if ok, err := f.store.DeleteThreadQueuedMessage(f.ctx, crew.ID, second, ""); err != nil || !ok {
		t.Fatal(ok, err)
	}
	want(secondPath, crewReplyCancelled, "")
}
